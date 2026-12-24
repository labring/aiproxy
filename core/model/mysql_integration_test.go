//nolint:testpackage
package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// TestMySQLIntegration covers migrations from scratch and across a restart,
// the background index builders, and the model operations whose SQL differs
// from PostgreSQL. It starts disposable MySQL and Redis containers, or uses the
// servers scripts/check-mysql.sh exposes through its probe ports.
func TestMySQLIntegration(t *testing.T) {
	dsn, redisAddr := mysqlIntegrationEndpoints(t)

	open := func() *gorm.DB {
		// The published port accepts and then drops connections until the
		// server has finished starting.
		db, err := openTestMySQL(dsn, time.Minute)
		require.NoError(t, err)

		return db
	}
	oldDB, oldLog, oldRDB, enabled, sqlite := DB, LogDB, common.RDB, common.RedisEnabled, common.UsingSQLite
	DB = open()
	LogDB = DB
	common.UsingSQLite = false
	common.RDB = redis.NewClient(&redis.Options{Addr: redisAddr})
	common.RedisEnabled = true
	t.Cleanup(func() {
		modelLocalCache.Flush()

		redisErr, dbErr := common.RDB.Close(), CloseDB()
		DB, LogDB, common.RDB, common.RedisEnabled, common.UsingSQLite = oldDB, oldLog, oldRDB, enabled, sqlite

		require.NoError(t, redisErr)
		require.NoError(t, dbErr)
	})
	require.NoError(t, common.RDB.Ping(t.Context()).Err())

	tables, err := DB.Migrator().GetTables()
	require.NoError(t, err)
	require.Empty(t, tables, "requires an empty probe database")

	reconnect := func() {
		require.NoError(t, CloseDB())

		DB = open()
		LogDB = DB
	}
	for _, phase := range []string{"fresh", "restart"} {
		if phase == "restart" {
			reconnect()
		}

		t.Run(phase, func(t *testing.T) {
			t.Run("main", func(t *testing.T) { require.NoError(t, migrateDB()) })
			// Run log migration and the background index builders separately to observe every error.
			t.Run("logs", func(t *testing.T) { require.NoError(t, migrateLogTables(LogDB)) })

			tables, err := DB.Migrator().GetTables()
			require.NoError(t, err)
			t.Logf("%d tables", len(tables))
			require.Len(t, tables, 32)
		})
		t.Run(phase+"_indexes", func(t *testing.T) {
			for name, build := range map[string]func(*gorm.DB) error{
				"log": CreateLogIndexes, "group_channel_log": CreateGroupChannelLogIndexes,
				"hour": CreateSummaryIndexs, "minute": CreateSummaryMinuteIndexs,
				"group_hour": CreateGroupSummaryIndexs, "group_minute": CreateGroupSummaryMinuteIndexs,
				"channel_hour": CreateGroupChannelSummaryIndexs, "channel_minute": CreateGroupChannelSummaryMinuteIndexs,
				"token_hour": CreateGroupChannelTokenSummaryIndexs, "token_minute": CreateGroupChannelTokenSummaryMinuteIndexs,
			} {
				t.Run(name, func(t *testing.T) { require.NoError(t, build(LogDB)) })
			}
		})
	}

	t.Run("token", checkMySQLToken)
	t.Run("mutations", checkMySQLMutations)
	t.Run("period", checkMySQLPeriodReset)
	t.Run("lease", checkMySQLLease)
	t.Run("summary", checkMySQLSummary)
	t.Run("store", checkMySQLStore)
	t.Run("queries", checkMySQLQueries)
	t.Run("mixed", checkMixedDatabases)
}

func mysqlIntegrationEndpoints(t *testing.T) (dsn, redisAddr string) {
	t.Helper()

	// Other MySQL-compatible engines are reached through the ports that
	// scripts/check-mysql.sh exports.
	probeSQLPort, probeRedisPort := os.Getenv("PROBE_SQL_PORT"), os.Getenv("PROBE_REDIS_PORT")
	if probeSQLPort != "" && probeRedisPort != "" {
		user, database := os.Getenv("PROBE_USER"), os.Getenv("PROBE_DB")
		if user == "" {
			user = "root"
		}

		if database == "" {
			database = "probe"
		}

		dsn = fmt.Sprintf(
			"mysql://%s:%s@127.0.0.1:%s/%s?charset=utf8mb4",
			user,
			os.Getenv("PROBE_PASSWORD"),
			probeSQLPort,
			database,
		)

		return dsn, net.JoinHostPort("127.0.0.1", probeRedisPort)
	}

	const (
		password = "aiproxy"
		database = "aiproxy_test"
	)

	ctx := t.Context()
	server := startTestContainer(t, ctx, testcontainers.ContainerRequest{
		Image:        "mysql:8.4",
		ExposedPorts: []string{"3306/tcp"},
		Env: map[string]string{
			"MYSQL_ROOT_PASSWORD": password,
			"MYSQL_DATABASE":      database,
		},
		// The documented setup compares identifiers case-sensitively.
		Cmd:        []string{"--character-set-server=utf8mb4", "--collation-server=utf8mb4_bin"},
		WaitingFor: wait.ForListeningPort("3306/tcp").WithStartupTimeout(2 * time.Minute),
	})
	cache := startTestContainer(t, ctx, testcontainers.ContainerRequest{
		Image:        "redis:7-alpine",
		ExposedPorts: []string{"6379/tcp"},
		WaitingFor:   wait.ForListeningPort("6379/tcp"),
	})

	serverHost, err := server.Host(ctx)
	require.NoError(t, err)

	serverPort, err := server.MappedPort(ctx, "3306")
	require.NoError(t, err)

	redisHost, err := cache.Host(ctx)
	require.NoError(t, err)

	redisPort, err := cache.MappedPort(ctx, "6379")
	require.NoError(t, err)

	dsn = fmt.Sprintf(
		"mysql://root:%s@%s/%s?charset=utf8mb4&timeout=10s",
		password,
		net.JoinHostPort(serverHost, serverPort.Port()),
		database,
	)

	return dsn, net.JoinHostPort(redisHost, redisPort.Port())
}

func startTestContainer(
	t *testing.T,
	ctx context.Context,
	req testcontainers.ContainerRequest,
) testcontainers.Container {
	t.Helper()

	container, err := testcontainers.GenericContainer(
		ctx,
		testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true},
	)
	require.NoError(t, err)

	// The test context is already canceled when cleanup functions run.
	t.Cleanup(func() { require.NoError(t, container.Terminate(context.Background())) })

	return container
}

func openTestMySQL(dsn string, timeout time.Duration) (*gorm.DB, error) {
	deadline := time.Now().Add(timeout)

	var lastErr error

	for time.Now().Before(deadline) {
		db, err := OpenMySQL(dsn)
		if err == nil {
			if err = db.Exec("SELECT 1").Error; err == nil {
				return db, nil
			}
		}

		if db != nil {
			_ = closeDB(db)
		}

		lastErr = err

		time.Sleep(500 * time.Millisecond)
	}

	if lastErr == nil {
		lastErr = errors.New("timed out connecting to mysql test database")
	}

	return nil, lastErr
}

func checkMySQLToken(t *testing.T) {
	group := Group{ID: "probe"}
	require.NoError(t, DB.Create(&group).Error)
	token := Token{Name: "probe", GroupID: group.ID, Scope: ChannelScopeGlobal}
	require.NoError(t, DB.Create(&token).Error)
	_, err := GetTokenByKeyForAuth(token.Key)
	require.NoError(t, err)
	cached, err := common.RDB.Exists(t.Context(), getTokenCacheKey(token.KeyHash)).Result()
	require.NoError(t, err)
	require.EqualValues(t, 1, cached)
	require.NoError(t, UpdateTokenStatus(token.ID, TokenStatusDisabled, "probe"))
	dbToken, err := GetTokenByID(token.ID)
	require.NoError(t, err)
	require.Equal(t, TokenStatusDisabled, dbToken.Status)

	// The local entry is updated in place.
	_, err = GetTokenByKeyForAuth(token.Key)
	require.ErrorContains(t, err, "disabled")
	t.Run("cached", func(t *testing.T) {
		// An instance without a local entry reads the new status from the
		// shared cache, under the key hash read back from MySQL.
		modelLocalCache.Flush()

		_, err := GetTokenByKeyForAuth(token.Key)
		require.ErrorContains(t, err, "disabled")
	})
	t.Run(
		"repeat",
		func(t *testing.T) { require.NoError(t, UpdateTokenStatus(token.ID, TokenStatusDisabled, "probe")) },
	)
	t.Run("delete", func(t *testing.T) {
		require.NoError(t, DeleteTokenByID(token.ID))

		var count int64
		require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.ID).Count(&count).Error)
		require.Zero(t, count)
		modelLocalCache.Flush()

		_, err := GetTokenByKeyForAuth(token.Key)
		require.ErrorContains(t, err, "invalid token")
	})
}

func checkMySQLSummary(t *testing.T) {
	const n = 32

	var g errgroup.Group
	g.SetLimit(8)

	for i := range n {
		g.Go(func() error {
			d := SummaryData{}
			d.RequestCount = 1

			d.TotalTokens = ZeroNullInt64(i + 1)
			if i%4 == 0 {
				d.RetryCount = 1
			}

			if err := UpsertSummaryMinute(
				SummaryMinuteUnique{ChannelID: 1, Model: "probe", MinuteTimestamp: 3600},
				d,
			); err != nil {
				return err
			}

			return UpsertSummary(
				SummaryUnique{ChannelID: 1, Model: "probe", HourTimestamp: 3600},
				d,
			)
		})
	}

	require.NoError(t, g.Wait())

	for _, model := range []any{&Summary{}, &SummaryMinute{}} {
		var rows []struct{ RequestCount, RetryCount, TotalTokens int64 }
		require.NoError(
			t,
			LogDB.Model(model).Select("request_count,retry_count,total_tokens").Find(&rows).Error,
		)
		require.Len(t, rows, 1)
		t.Logf("%T %+v", model, rows[0])
		require.EqualValues(t, n, rows[0].RequestCount)
		require.EqualValues(t, n/4, rows[0].RetryCount)
		require.EqualValues(t, n*(n+1)/2, rows[0].TotalTokens)
	}

	fields := SummarySelectFields{"request_count", "retry_count", "total_tokens"}
	hours, err := getChartData(time.Time{}, time.Time{}, 1, "probe", TimeSpanHour, time.UTC, fields)
	require.NoError(t, err)
	minutes, err := getChartDataMinute(
		time.Time{},
		time.Time{},
		1,
		"probe",
		TimeSpanMinute,
		time.UTC,
		fields,
	)
	require.NoError(t, err)

	for _, chart := range [][]ChartData{hours, minutes} {
		require.Len(t, chart, 1)
		require.EqualValues(t, n, chart[0].RequestCount)
		require.EqualValues(t, n/4, chart[0].RetryCount)
		require.EqualValues(t, n*(n+1)/2, chart[0].TotalTokens)
	}
}

func checkMySQLStore(t *testing.T) {
	t.Run("concurrent", func(t *testing.T) {
		var g errgroup.Group

		id := common.ShortUUID()

		winners := make(chan int, 8)
		for i := range 8 {
			g.Go(func() error {
				s, err := SaveIfNotExistStoreByScope(
					&StoreV2{ID: id, GroupID: "probe", TokenID: 1, ChannelID: i + 1},
					ChannelScopeGroup,
				)
				if err != nil {
					return err
				}

				winners <- s.ChannelID

				return nil
			})
		}

		require.NoError(t, g.Wait())
		close(winners)

		row, err := GetStoreByScope("probe", 1, id, ChannelScopeGroup)
		require.NoError(t, err)

		for winner := range winners {
			require.Equal(t, row.ChannelID, winner)
		}
	})

	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired_%t", expired), func(t *testing.T) {
			s := StoreV2{ID: t.Name(), GroupID: "probe", TokenID: 1, ChannelID: 1}
			if expired {
				s.ExpiresAt = time.Now().Add(-time.Hour)
			}

			require.NoError(t, LogDB.Create(&s).Error)
			next := &StoreV2{ID: s.ID, GroupID: s.GroupID, TokenID: s.TokenID, ChannelID: 2}
			saved, err := SaveStoreWithOption(next, SaveStoreOption{MinUpdateInterval: time.Hour})
			require.NoError(t, err)

			want := 1
			if expired {
				want = 2
			}

			require.Equal(t, want, saved.ChannelID)
		})
	}
}

func checkMySQLQueries(t *testing.T) {
	t.Run("options", func(t *testing.T) {
		oldKeys := optionKeys
		t.Cleanup(func() { optionKeys = oldKeys })

		optionKeys = []string{"LogStorageHours"}
		require.NoError(t, saveOption(optionKeys[0], "12"))

		options, err := GetAllOption()
		require.NoError(t, err)
		require.Len(t, options, 1)
		require.Equal(t, "12", options[0].Value)
	})
	t.Run("search", func(t *testing.T) {
		_, total, err := SearchGroup("PROBE", 1, 10, "", 0)
		require.NoError(t, err)
		require.Positive(t, total)

		// The key column is a reserved word, and the LIKE wildcards in a
		// keyword are matched literally without regard to case.
		group := Group{ID: "search"}
		require.NoError(t, DB.Create(&group).Error)

		names := []string{"Rate_100%", "RateX100Q", "bang!name", "bangXname", "plain"}
		for _, name := range names {
			require.NoError(
				t,
				DB.Create(&Token{Name: EmptyNullString(name), GroupID: group.ID}).Error,
			)
		}

		for keyword, want := range map[string]int64{
			"":     int64(len(names)),
			"_":    1,
			"%":    1,
			"!":    1,
			"rAtE": 2,
			"NAME": 2,
		} {
			_, total, err := SearchGroupTokens(group.ID, keyword, 1, 10, "", 0, "", "")
			require.NoError(t, err, keyword)
			require.Equal(t, want, total, keyword)
		}
	})
	t.Run("zero_time", func(t *testing.T) {
		// Unset timestamps are stored as NULL, which strict MySQL accepts.
		group := Group{ID: "zero_time"}
		require.NoError(t, DB.Create(&group).Error)

		token := Token{Name: "zero_time", GroupID: group.ID}
		require.NoError(t, DB.Create(&token).Error)
		stored, err := GetTokenByID(token.ID)
		require.NoError(t, err)
		require.True(t, stored.ExpiredAt.IsZero())
		require.True(t, stored.PeriodLastUpdateTime.IsZero())
	})
	t.Run("ip_groups", func(t *testing.T) {
		for _, group := range []string{"A,B", "B", "B"} {
			require.NoError(
				t,
				LogDB.Create(
					&Log{
						IP:        "192.0.2.1",
						GroupID:   group,
						Model:     "probe",
						CreatedAt: time.Now().Add(-time.Hour),
					},
				).Error,
			)
		}

		groups, err := GetIPGroups(2, time.Time{}, time.Time{})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"A,B", "B"}, groups["192.0.2.1"])
		groups, err = GetIPGroups(3, time.Time{}, time.Now())
		require.NoError(t, err)
		require.Empty(t, groups)
		require.NoError(t, cleanLogTable[Log](time.Now(), 1))

		var count int64
		require.NoError(t, LogDB.Model(&Log{}).Count(&count).Error)
		require.EqualValues(t, 2, count)
	})
	t.Run("async_cleanup", func(t *testing.T) {
		// Each call deletes one batch through a derived table.
		old := time.Now().Add(-2 * time.Hour)

		rows := []AsyncUsageInfo{
			{RequestID: "done_old_1", Status: AsyncUsageStatusCompleted, UpdatedAt: old},
			{RequestID: "done_old_2", Status: AsyncUsageStatusFailed, UpdatedAt: old},
			{RequestID: "done_old_3", Status: AsyncUsageStatusCompleted, UpdatedAt: old},
			{RequestID: "pending_old", Status: AsyncUsageStatusPending, UpdatedAt: old},
			{RequestID: "done_new", Status: AsyncUsageStatusCompleted, UpdatedAt: time.Now()},
		}
		for _, row := range rows {
			require.NoError(t, LogDB.Create(&row).Error)
		}

		for range 3 {
			require.NoError(t, CleanupFinishedAsyncUsages(time.Hour, 1))
		}

		for rowID, want := range map[string]int64{
			"done_old_1": 0, "done_old_2": 0, "done_old_3": 0, "pending_old": 1, "done_new": 1,
		} {
			var count int64
			require.NoError(
				t,
				LogDB.Model(&AsyncUsageInfo{}).Where("request_id = ?", rowID).Count(&count).Error,
			)
			require.Equal(t, want, count, rowID)
		}
	})
	t.Run("maintenance", func(t *testing.T) { require.NoError(t, optimizeLog()) })
	t.Run("large_detail", func(t *testing.T) {
		row := Log{
			Model:         "probe",
			RequestDetail: &RequestDetail{RequestBody: strings.Repeat("x", 131072)},
		}
		require.NoError(t, LogDB.Create(&row).Error)

		var loaded RequestDetail
		require.NoError(t, LogDB.Where("log_id = ?", row.ID).First(&loaded).Error)
		require.Equal(t, len(row.RequestDetail.RequestBody), len(loaded.RequestBody))
	})
}

func checkMySQLMutations(t *testing.T) {
	group := Group{ID: "existing"}
	require.NoError(t, DB.Create(&group).Error)
	token := Token{Name: "backfill", GroupID: group.ID}
	require.NoError(t, DB.Create(&token).Error)
	require.NoError(t, DB.Model(&token).UpdateColumn("key_hash", "").Error)
	require.NoError(t, migrateTokenKeyHash())

	current, err := GetTokenByID(token.ID)
	require.NoError(t, err)
	require.Equal(t, HashTokenKey(token.Key), current.KeyHash)
	require.NoError(t, UpdateGroupTokenName(group.ID, token.ID, "changed"))
	require.NoError(t, UpdateTokenUsedAmount(token.ID, 2.5, 1))
	require.NoError(t, UpdateGroupUsedAmountAndRequestCount(group.ID, 2.5, 1))
	updated, err := UpdateGroupToken(token.ID, group.ID, UpdateTokenRequest{Quota: new(10.0)})
	require.NoError(t, err)
	require.Equal(t, "changed", string(updated.Name))
	require.InDelta(t, 2.5, updated.UsedAmount, 0.001)
	require.Equal(t, 1, updated.RequestCount)

	rotated, key, err := RotateGroupToken(group.ID, token.ID, TokenRotateModeHash, nil)
	require.NoError(t, err)
	require.Empty(t, rotated.Key)
	require.Equal(t, HashTokenKey(key), rotated.KeyHash)
	require.Equal(t, "changed", string(rotated.Name))

	_, err = GetTokenByKeyForAuth(key)
	require.NoError(t, err)
	require.NoError(t, DeleteGroupTokensByIDs("other", []int{token.ID}))
	_, err = GetTokenByID(token.ID)
	require.NoError(t, err)
	require.NoError(t, DeleteGroupTokensByIDs(group.ID, []int{token.ID}))
	modelLocalCache.Flush()

	_, err = GetTokenByKeyForAuth(key)
	require.ErrorContains(t, err, "invalid token")

	// Missing rows report not found instead of touching the cache.
	require.ErrorIs(t, DeleteTokenByID(token.ID), gorm.ErrRecordNotFound)
	require.ErrorIs(
		t,
		UpdateTokenStatus(token.ID, TokenStatusDisabled, "probe"),
		gorm.ErrRecordNotFound,
	)

	channel := Channel{Name: "before", Key: "test", Type: 1}
	require.NoError(t, DB.Create(&channel).Error)

	patch := ChannelPatch{Name: new("after")}
	require.NoError(t, UpdateChannel(&Channel{ID: channel.ID}, &patch))

	channels, _, err := SearchChannels("AFTER", 1, 10, ChannelFilter{Key: "test"}, "")
	require.NoError(t, err)
	require.Len(t, channels, 1)
}

func checkMySQLPeriodReset(t *testing.T) {
	const missing = 1 << 30

	group := Group{ID: "period"}
	require.NoError(t, DB.Create(&group).Error)

	last := time.Now().Add(-25 * time.Hour)
	token := Token{
		Name:                 "period",
		GroupID:              group.ID,
		UsedAmount:           5,
		PeriodQuota:          10,
		PeriodType:           PeriodTypeDaily,
		PeriodLastUpdateTime: last,
	}
	require.NoError(t, DB.Create(&token).Error)

	// The cache is populated so the reset has a shared entry to update.
	_, err := GetTokenByKeyForAuth(token.Key)
	require.NoError(t, err)

	require.ErrorIs(t, ResetTokenPeriodUsage(missing), gorm.ErrRecordNotFound)

	require.NoError(t, ResetTokenPeriodUsage(token.ID))

	reset, err := GetTokenByID(token.ID)
	require.NoError(t, err)
	require.Equal(t, 5.0, reset.PeriodLastUpdateAmount)
	require.True(t, reset.PeriodLastUpdateTime.After(last))
	// The new period starts on a day boundary, otherwise every request resets again.
	require.True(
		t,
		utcDayStart(reset.PeriodLastUpdateTime).Equal(reset.PeriodLastUpdateTime),
	)
	needsReset, err := reset.NeedsPeriodReset()
	require.NoError(t, err)
	require.False(t, needsReset)

	cacheKey := getTokenCacheKey(token.KeyHash)
	amount, err := common.RDB.HGet(t.Context(), cacheKey, "plua").Result()
	require.NoError(t, err)
	require.Equal(t, "5", amount)

	raw, err := common.RDB.HGet(t.Context(), cacheKey, "plut").Result()
	require.NoError(t, err)

	var cachedAt redisTime
	require.NoError(t, cachedAt.ScanRedis(raw))
	require.True(t, time.Time(cachedAt).Equal(reset.PeriodLastUpdateTime))
}

func checkMySQLLease(t *testing.T) {
	now := time.Now()
	info := AsyncUsageInfo{RequestID: "lease", NextPollAt: now.Add(-time.Minute)}
	require.NoError(t, LogDB.Create(&info).Error)

	var (
		wins    atomic.Int32
		workers errgroup.Group
	)
	for i := range 8 {
		workers.Go(func() error {
			claimed, err := TryClaimAsyncUsageInfo(
				&AsyncUsageInfo{ID: info.ID},
				fmt.Sprintf("worker-%d", i),
				now.Add(time.Minute),
				now,
			)
			if claimed {
				wins.Add(1)
			}

			return err
		})
	}

	require.NoError(t, workers.Wait())
	require.EqualValues(t, 1, wins.Load())
	require.NoError(t, LogDB.First(&info, info.ID).Error)
	next := AsyncUsageInfo{ID: info.ID}
	claimed, err := TryClaimAsyncUsageInfo(
		&next,
		"new",
		now.Add(3*time.Minute),
		now.Add(2*time.Minute),
	)
	require.NoError(t, err)
	require.True(t, claimed)

	saved, err := SaveClaimedAsyncUsageResult(
		&info,
		Usage{TotalTokens: 1},
		UsageContext{},
		Amount{},
	)
	require.NoError(t, err)
	require.False(t, saved)
	saved, err = SaveClaimedAsyncUsageResult(&next, Usage{TotalTokens: 2}, UsageContext{}, Amount{})
	require.NoError(t, err)
	require.True(t, saved)
}

func checkMixedDatabases(t *testing.T) {
	primary, logs := DB, LogDB
	sqlite, err := OpenSQLite(filepath.Join(t.TempDir(), "mixed.db"))
	require.NoError(t, err)
	t.Cleanup(func() {
		DB, LogDB = primary, logs

		require.NoError(t, closeDB(sqlite))
	})
	require.NoError(t, sqlite.AutoMigrate(&Group{}, &Log{}))
	DB = sqlite
	_, _, err = SearchGroup("mixed", 1, 10, "", 0)
	require.NoError(t, err)
	require.NoError(t, optimizeLog())

	DB, LogDB = primary, sqlite
	_, _, err = SearchGroup("PROBE", 1, 10, "", 0)
	require.NoError(t, err)
	require.NoError(t, optimizeLog())
}
