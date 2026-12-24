package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/config"
	"github.com/labring/aiproxy/core/common/env"
	// import fastjson serializer
	_ "github.com/labring/aiproxy/core/common/fastJSONSerializer"
	"github.com/labring/aiproxy/core/common/notify"
	log "github.com/sirupsen/logrus"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

var (
	DB    *gorm.DB
	LogDB *gorm.DB
)

func chooseDB(envName string) (*gorm.DB, error) {
	dsn := os.Getenv(envName)

	switch {
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		// Use PostgreSQL
		log.Info("using PostgreSQL as database")

		return OpenPostgreSQL(dsn)
	case strings.HasPrefix(dsn, "mysql://"):
		return OpenMySQL(dsn)
	case dsn == "":
		// Use SQLite
		absPath, err := filepath.Abs(common.SQLitePath)
		if err != nil {
			return nil, fmt.Errorf("failed to get absolute path of SQLite database: %w", err)
		}

		log.Info("SQL_DSN not set, using SQLite as database: ", absPath)

		return OpenSQLite(absPath)
	default:
		return nil, fmt.Errorf(
			"unsupported %s: expected postgres://, postgresql:// or mysql://",
			envName,
		)
	}
}

func newDBLogger() gormLogger.Interface {
	var logLevel gormLogger.LogLevel
	if config.DebugSQLEnabled {
		logLevel = gormLogger.Info
	} else {
		logLevel = gormLogger.Warn
	}

	return gormLogger.New(
		log.StandardLogger(),
		gormLogger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logLevel,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      !config.DebugSQLEnabled,
			Colorful:                  common.NeedColor(),
		},
	)
}

func OpenPostgreSQL(dsn string) (*gorm.DB, error) {
	return gorm.Open(postgres.New(postgres.Config{
		DSN:                  dsn,
		PreferSimpleProtocol: true, // disables implicit prepared statement usage
	}), &gorm.Config{
		PrepareStmt:                              true, // precompile SQL
		TranslateError:                           true,
		Logger:                                   newDBLogger(),
		DisableForeignKeyConstraintWhenMigrating: false,
		IgnoreRelationshipsWhenMigrating:         false,
	})
}

func OpenMySQL(dsn string) (*gorm.DB, error) {
	cfg, err := mysqlConfig(dsn)
	if err != nil {
		return nil, err
	}

	cfg.ParseTime = true
	// Match PostgreSQL and SQLite for idempotent updates. Store conflicts
	// are resolved by reading the winning row, not by the affected row count.
	cfg.ClientFoundRows = true
	// Do not keep one server cursor per distinct statement on OceanBase.
	return gorm.Open(
		mysqlDialect{&mysql.Dialector{Config: &mysql.Config{DSN: cfg.FormatDSN(), DSNConfig: cfg}}},
		&gorm.Config{
			TranslateError:                           true,
			Logger:                                   newDBLogger(),
			DisableForeignKeyConstraintWhenMigrating: false,
			IgnoreRelationshipsWhenMigrating:         false,
		},
	)
}

func OpenSQLite(sqlitePath string) (*gorm.DB, error) {
	baseDir := filepath.Dir(sqlitePath)
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create base directory: %w", err)
	}

	dsn := fmt.Sprintf("%s?_busy_timeout=%d", sqlitePath, common.SQLiteBusyTimeout)

	switch mode := strings.ToUpper(strings.TrimSpace(common.SQLiteJournalMode)); mode {
	case "", "WAL":
		dsn += "&_pragma=journal_mode(WAL)"
	case "DELETE", "TRUNCATE", "PERSIST", "MEMORY":
		dsn += "&_pragma=journal_mode(" + mode + ")"
	default:
		log.Warn(
			"unknown SQLITE_JOURNAL_MODE " + mode + ", the journal mode of the database is left as it is",
		)
	}

	return gorm.Open(sqlite.Open(dsn), &gorm.Config{
		PrepareStmt:                              true, // precompile SQL
		TranslateError:                           true,
		Logger:                                   newDBLogger(),
		DisableForeignKeyConstraintWhenMigrating: false,
		IgnoreRelationshipsWhenMigrating:         false,
	})
}

func InitDB() error {
	var err error

	DB, err = chooseDB("SQL_DSN")
	if err != nil {
		return fmt.Errorf("failed to initialize database: %w", err)
	}

	common.UsingSQLite = DB.Name() == "sqlite"
	setDBConns(DB)

	if config.DisableAutoMigrateDB {
		return nil
	}

	log.Info("database migration started")

	if err = migrateDB(); err != nil {
		log.Fatal("failed to migrate database: " + err.Error())
		return fmt.Errorf("failed to migrate database: %w", err)
	}

	log.Info("database migrated")

	return nil
}

func migrateDB() error {
	// must run before AutoMigrate: backfilling key_hash after the unique
	// index exists would fail on duplicate empty values
	if err := migrateTokenKeyHash(); err != nil {
		return err
	}

	err := DB.AutoMigrate(
		&Channel{},
		&ChannelTest{},
		&GroupChannel{},
		&GroupChannelTest{},
		&Token{},
		&PublicMCP{},
		&GroupModelConfig{},
		&GroupScopeModelConfig{},
		&PublicMCPReusingParam{},
		&GroupMCP{},
		&Group{},
		&Option{},
		&ModelConfig{},
		&AuditLog{},
	)
	if err != nil {
		return err
	}

	// hashed tokens keep key empty, which the legacy unique index rejects;
	// tolerate the multi-replica race where another instance dropped it first
	migrator := DB.Migrator()
	if migrator.HasIndex(&Token{}, "idx_tokens_key") {
		if err := migrator.DropIndex(&Token{}, "idx_tokens_key"); err != nil &&
			migrator.HasIndex(&Token{}, "idx_tokens_key") {
			return err
		}
	}

	return nil
}

// tokenKeyHashMigrationBatch bounds the per-statement work of the key_hash
// backfill; one CASE update per batch instead of one update per row.
const tokenKeyHashMigrationBatch = 500

// tokenKeyHashNeedsBackfill reports whether any row still lacks key_hash. The
// probe targets the key_hash index so completed deployments skip in O(log n)
// on every restart instead of scanning the table.
func tokenKeyHashNeedsBackfill(migrator gorm.Migrator) (bool, error) {
	if !migrator.HasColumn(&Token{}, "key_hash") {
		return true, nil
	}

	if !migrator.HasIndex(&Token{}, "idx_tokens_key_hash") {
		// column exists but the migration did not finish (crash mid-run)
		return true, nil
	}

	var id int

	err := DB.Model(&Token{}).
		Select("id").
		Where("key_hash = ''").
		Not(map[string]any{"key": ""}).
		Limit(1).
		Scan(&id).
		Error

	return id != 0, err
}

// migrateTokenKeyHash backfills key_hash for tokens created before the
// column existed. HMACs cannot be computed in portable SQL, so raw keys are
// hashed in Go, batched through CASE updates. Everything is idempotent:
// concurrent replicas write identical values, and a crash mid-run resumes on
// the next start. Until the backfill finishes, the legacy unique index on
// key is still in place, so key uniqueness holds while key_hash is built.
func migrateTokenKeyHash() error {
	migrator := DB.Migrator()
	if !migrator.HasTable(&Token{}) {
		return nil
	}

	needs, err := tokenKeyHashNeedsBackfill(migrator)
	if err != nil {
		return err
	}

	if !needs {
		return nil
	}

	log.Info("token key_hash migration started")

	if !migrator.HasColumn(&Token{}, "key_hash") {
		err = DB.Exec(
			"ALTER TABLE tokens ADD COLUMN key_hash varchar(64) NOT NULL DEFAULT ''",
		).Error
		if err != nil && !migrator.HasColumn(&Token{}, "key_hash") {
			// another replica added the column first
			return err
		}
	}

	var (
		total  int
		lastID int
		batch  []*Token
	)

	for {
		err = DB.Model(&Token{}).
			Select("id", "key").
			Where("id > ? AND key_hash = ''", lastID).Not(map[string]any{"key": ""}).
			Order("id").
			Limit(tokenKeyHashMigrationBatch).
			Find(&batch).Error
		if err != nil {
			return err
		}

		if len(batch) == 0 {
			break
		}

		if err = backfillTokenKeyHashBatch(batch); err != nil {
			return err
		}

		lastID = batch[len(batch)-1].ID
		total += len(batch)
		batch = batch[:0]
	}

	if total > 0 {
		log.Infof("token key_hash migration backfilled %d tokens", total)
	}

	return nil
}

// backfillTokenKeyHashBatch writes one CASE update for the whole batch.
func backfillTokenKeyHashBatch(batch []*Token) error {
	var (
		statement strings.Builder
		args      = make([]any, 0, len(batch)*2+len(batch))
	)

	statement.WriteString("UPDATE tokens SET key_hash = CASE id ")

	for _, token := range batch {
		statement.WriteString("WHEN ? THEN ? ")

		args = append(args, token.ID, HashTokenKey(token.Key))
	}

	statement.WriteString("END WHERE id IN (")
	statement.WriteString(strings.TrimSuffix(strings.Repeat("?,", len(batch)), ","))
	statement.WriteString(")")

	for _, token := range batch {
		args = append(args, token.ID)
	}

	return DB.Exec(statement.String(), args...).Error
}

func InitLogDB(batchSize int) error {
	if os.Getenv("LOG_SQL_DSN") == "" {
		LogDB = DB
	} else {
		log.Info("using log database for table logs")

		var err error

		LogDB, err = chooseDB("LOG_SQL_DSN")
		if err != nil {
			return fmt.Errorf("failed to initialize log database: %w", err)
		}

		setDBConns(LogDB)
	}

	if config.DisableAutoMigrateDB {
		return nil
	}

	log.Info("log database migration started")

	err := migrateLogDB(batchSize)
	if err != nil {
		// ignore migrate log error when use double database
		if LogDB == DB {
			return fmt.Errorf("failed to migrate log database: %w", err)
		}

		log.Errorf("failed to migrate log database: %v", err)
		log.Warn("log database migration with backend started")

		go migrateLogDBBackend(batchSize)
	} else {
		log.Info("log database migrated")
	}

	return nil
}

func migrateLogDBBackend(batchSize int) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		err := migrateLogDB(batchSize)
		if err == nil {
			return
		}

		log.Errorf("failed to migrate log database: %v", err)
		ticker.Reset(time.Minute)
	}
}

func migrateLogTables(db *gorm.DB) error {
	return db.AutoMigrate(
		&Log{},
		&GroupChannelLog{},
		&RequestDetail{},
		&GroupChannelRequestDetail{},
		&RetryLog{},
		&GroupChannelRetryLog{},
		&GroupSummary{},
		&GroupChannelSummary{},
		&GroupChannelTokenSummary{},
		&Summary{},
		&ConsumeError{},
		&AsyncUsageInfo{},
		&StoreV2{},
		&GroupChannelStoreV2{},
		&SummaryMinute{},
		&GroupSummaryMinute{},
		&GroupChannelSummaryMinute{},
		&GroupChannelTokenSummaryMinute{},
	)
}

func migrateLogDB(batchSize int) error {
	// Pre-migration cleanup to remove expired data
	err := preMigrationCleanup(batchSize)
	if err != nil {
		log.Warn("failed to perform pre-migration cleanup: ", err.Error())
	}

	err = migrateLogTables(LogDB)
	if err != nil {
		return err
	}

	go func() {
		err := CreateLogIndexes(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createLogIndexes",
				time.Minute*10,
				"failed to create log indexes",
				err.Error(),
			)
		}

		err = CreateSummaryIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createSummaryIndexs",
				time.Minute*10,
				"failed to create summary indexs",
				err.Error(),
			)
		}

		err = CreateGroupSummaryIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupSummaryIndexs",
				time.Minute*10,
				"failed to create group summary indexs",
				err.Error(),
			)
		}

		err = CreateGroupChannelSummaryIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupChannelSummaryIndexs",
				time.Minute*10,
				"failed to create group channel summary indexs",
				err.Error(),
			)
		}

		err = CreateGroupChannelTokenSummaryIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupChannelTokenSummaryIndexs",
				time.Minute*10,
				"failed to create group channel token summary indexs",
				err.Error(),
			)
		}

		err = CreateSummaryMinuteIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createSummaryMinuteIndexs",
				time.Minute*10,
				"failed to create summary minute indexs",
				err.Error(),
			)
		}

		err = CreateGroupSummaryMinuteIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createSummaryMinuteIndexs",
				time.Minute*10,
				"failed to create group summary minute indexs",
				err.Error(),
			)
		}

		err = CreateGroupChannelSummaryMinuteIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupChannelSummaryMinuteIndexs",
				time.Minute*10,
				"failed to create group channel summary minute indexs",
				err.Error(),
			)
		}

		err = CreateGroupChannelTokenSummaryMinuteIndexs(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupChannelTokenSummaryMinuteIndexs",
				time.Minute*10,
				"failed to create group channel token summary minute indexs",
				err.Error(),
			)
		}

		err = CreateGroupChannelLogIndexes(LogDB)
		if err != nil {
			notify.ErrorThrottle(
				"createGroupChannelLogIndexes",
				time.Minute*10,
				"failed to create group channel log indexs",
				err.Error(),
			)
		}
	}()

	return nil
}

func setDBConns(db *gorm.DB) {
	if config.DebugSQLEnabled {
		db = db.Debug()
	}

	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal("failed to connect database: " + err.Error())
		return
	}

	sqlDB.SetMaxIdleConns(int(env.Int64("SQL_MAX_IDLE_CONNS", 100)))
	sqlDB.SetMaxOpenConns(int(env.Int64("SQL_MAX_OPEN_CONNS", 1000)))
	sqlDB.SetConnMaxLifetime(time.Second * time.Duration(env.Int64("SQL_MAX_LIFETIME", 60)))
}

func closeDB(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}

	err = sqlDB.Close()

	return err
}

func CloseDB() error {
	if LogDB != DB {
		err := closeDB(LogDB)
		if err != nil {
			return err
		}
	}

	return closeDB(DB)
}

func ignoreNoSuchTable(err error) bool {
	message := err.Error()
	return strings.Contains(message, "no such table") ||
		strings.Contains(message, "does not exist") || strings.Contains(message, "doesn't exist")
}

// preMigrationCleanup cleans up expired logs and request details before migration
// to reduce database size and improve migration performance
func preMigrationCleanup(batchSize int) error {
	log.Info("starting pre-migration cleanup of expired data")

	// Clean up logs
	err := preMigrationCleanupLogs(batchSize)
	if err != nil {
		if ignoreNoSuchTable(err) {
			log.Warn("skip pre-migration logs cleanup: ", err.Error())
		} else {
			return fmt.Errorf("failed to cleanup logs: %w", err)
		}
	}

	err = preMigrationCleanupGroupChannelLogs(batchSize)
	if err != nil {
		if ignoreNoSuchTable(err) {
			log.Warn("skip pre-migration group channel logs cleanup: ", err.Error())
		} else {
			return fmt.Errorf("failed to cleanup group channel logs: %w", err)
		}
	}

	// Clean up retry logs
	err = preMigrationCleanupRetryLogs(batchSize)
	if err != nil {
		if ignoreNoSuchTable(err) {
			log.Warn("skip pre-migration retry logs cleanup: ", err.Error())
		} else {
			return fmt.Errorf("failed to cleanup retry logs: %w", err)
		}
	}

	// Clean up request details
	err = preMigrationCleanupRequestDetails(batchSize)
	if err != nil {
		if ignoreNoSuchTable(err) {
			log.Warn("skip pre-migration request details cleanup: ", err.Error())
		} else {
			return fmt.Errorf("failed to cleanup request details: %w", err)
		}
	}

	// Clean up expired stores
	err = preMigrationCleanupStores()
	if err != nil {
		if ignoreNoSuchTable(err) {
			log.Warn("skip pre-migration stores cleanup: ", err.Error())
		} else {
			return fmt.Errorf("failed to cleanup stores: %w", err)
		}
	}

	log.Info("pre-migration cleanup completed")

	return nil
}

// preMigrationCleanupLogs cleans up expired logs using ID-based batch deletion
func preMigrationCleanupLogs(batchSize int) error {
	logStorageHours := config.GetLogStorageHours()
	if logStorageHours == 0 {
		return nil
	}

	if batchSize <= 0 {
		batchSize = defaultCleanLogBatchSize
	}

	cutoffTime := time.Now().Add(-time.Duration(logStorageHours) * time.Hour)

	return preMigrationCleanupLogTable[Log](cutoffTime, batchSize, "log")
}

func preMigrationCleanupGroupChannelLogs(batchSize int) error {
	logStorageHours := config.GetEffectiveGroupChannelLogStorageHours()
	if logStorageHours == 0 {
		return nil
	}

	if batchSize <= 0 {
		batchSize = defaultCleanLogBatchSize
	}

	cutoffTime := time.Now().Add(-time.Duration(logStorageHours) * time.Hour)

	return preMigrationCleanupLogTable[GroupChannelLog](cutoffTime, batchSize, "group channel log")
}

func preMigrationCleanupLogTable[T any](cutoffTime time.Time, batchSize int, name string) error {
	ids := make([]int, 0, batchSize)

	for {
		ids = ids[:0]

		err := LogDB.Model(new(T)).
			Select("id").
			Where("created_at < ?", cutoffTime).
			Limit(batchSize).
			Find(&ids).Error
		if err != nil {
			return err
		}

		// If no IDs found, we're done
		if len(ids) == 0 {
			break
		}

		// Delete by IDs
		err = LogDB.Where("id IN (?)", ids).
			Session(&gorm.Session{SkipDefaultTransaction: true}).
			Delete(new(T)).Error
		if err != nil {
			return err
		}

		log.Infof("deleted %d expired %s records", len(ids), name)

		// If we got less than batchSize, we're done
		if len(ids) < batchSize {
			break
		}
	}

	return nil
}

// preMigrationCleanupRetryLogs cleans up expired logs using ID-based batch deletion
func preMigrationCleanupRetryLogs(batchSize int) error {
	if batchSize <= 0 {
		batchSize = defaultCleanLogBatchSize
	}

	logStorageHours := resolveRetryLogStorageHours()
	if logStorageHours != 0 {
		cutoffTime := time.Now().Add(-time.Duration(logStorageHours) * time.Hour)
		if err := preMigrationCleanupLogTable[RetryLog](
			cutoffTime,
			batchSize,
			"retry log",
		); err != nil {
			return err
		}
	}

	groupLogStorageHours := resolveGroupChannelRetryLogStorageHours()
	if groupLogStorageHours != 0 {
		cutoffTime := time.Now().Add(-time.Duration(groupLogStorageHours) * time.Hour)
		if err := preMigrationCleanupLogTable[GroupChannelRetryLog](
			cutoffTime,
			batchSize,
			"group channel retry log",
		); err != nil {
			return err
		}
	}

	return nil
}

// preMigrationCleanupRequestDetails cleans up expired request details using ID-based batch deletion
func preMigrationCleanupRequestDetails(batchSize int) error {
	if batchSize <= 0 {
		batchSize = defaultCleanLogBatchSize
	}

	detailStorageHours := resolveLogDetailStorageHours()
	if detailStorageHours != 0 {
		cutoffTime := time.Now().Add(-time.Duration(detailStorageHours) * time.Hour)
		if err := preMigrationCleanupRequestDetailTable[RequestDetail](
			cutoffTime,
			batchSize,
			"request detail",
		); err != nil {
			return err
		}
	}

	groupDetailStorageHours := resolveGroupChannelLogDetailStorageHours()
	if groupDetailStorageHours != 0 {
		cutoffTime := time.Now().Add(-time.Duration(groupDetailStorageHours) * time.Hour)
		if err := preMigrationCleanupRequestDetailTable[GroupChannelRequestDetail](
			cutoffTime,
			batchSize,
			"group channel request detail",
		); err != nil {
			return err
		}
	}

	return nil
}

func preMigrationCleanupRequestDetailTable[T any](
	cutoffTime time.Time,
	batchSize int,
	name string,
) error {
	ids := make([]int, 0, batchSize)

	for {
		ids = ids[:0]

		err := LogDB.Model(new(T)).
			Select("id").
			Where("created_at < ?", cutoffTime).
			Limit(batchSize).
			Find(&ids).Error
		if err != nil {
			return err
		}

		if len(ids) == 0 {
			break
		}

		err = LogDB.Where("id IN (?)", ids).
			Session(&gorm.Session{SkipDefaultTransaction: true}).
			Delete(new(T)).Error
		if err != nil {
			return err
		}

		log.Infof("deleted %d expired %s records", len(ids), name)

		if len(ids) < batchSize {
			break
		}
	}

	return nil
}

func preMigrationCleanupStores() error {
	if err := LogDB.
		Session(&gorm.Session{SkipDefaultTransaction: true}).
		Where("expires_at < ?", time.Now()).
		Delete(&StoreV2{}).
		Error; err != nil {
		return err
	}

	return LogDB.
		Session(&gorm.Session{SkipDefaultTransaction: true}).
		Where("expires_at < ?", time.Now()).
		Delete(&GroupChannelStoreV2{}).
		Error
}
