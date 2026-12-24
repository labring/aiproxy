package model

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type mysqlDialect struct{ *mysql.Dialector }

// Unset timestamps are nullable. The MySQL driver otherwise serializes
// time.Time{} as 0000-00-00, which strict MySQL rejects.
func (d mysqlDialect) BindVarTo(w clause.Writer, stmt *gorm.Statement, value any) {
	if timestamp, ok := value.(time.Time); ok && timestamp.IsZero() && len(stmt.Vars) > 0 {
		stmt.Vars[len(stmt.Vars)-1] = nil
	}

	d.Dialector.BindVarTo(w, stmt, value)
}

// mysqlConfig accepts both URLs and the native driver DSNs used by One API imports.
func mysqlConfig(dsn string) (*driver.Config, error) {
	raw := strings.TrimPrefix(dsn, "mysql://")
	if raw != dsn && !strings.Contains(raw, "@tcp(") && !strings.Contains(raw, "@unix(") {
		u, err := url.Parse(dsn)
		if err != nil || u.Hostname() == "" || u.User.Username() == "" || u.Fragment != "" ||
			u.Path == "" ||
			strings.Contains(u.Path[1:], "/") {
			return nil, errors.New("invalid MySQL URL")
		}

		port := u.Port()
		if port == "" {
			port = "3306"
		}

		cfg, err := driver.ParseDSN(
			"tcp(" + net.JoinHostPort(u.Hostname(), port) + ")" + u.RequestURI(),
		)
		if err != nil || cfg.DBName == "" {
			return nil, errors.New("invalid MySQL database or parameters")
		}

		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()

		return cfg, nil
	}

	cfg, err := driver.ParseDSN(raw)
	if err != nil || cfg.DBName == "" {
		return nil, errors.New("invalid MySQL DSN")
	}

	return cfg, nil
}

// likeCondition takes a model column name, never a user-supplied expression.
func likeCondition(db *gorm.DB, column string) string {
	name := db.Statement.Quote(column)
	switch db.Name() {
	case "postgres":
		return name + " ILIKE ? ESCAPE '!'"
	case "mysql":
		return "LOWER(" + name + ") LIKE LOWER(?) ESCAPE '!'"
	default:
		return name + " LIKE ? ESCAPE '!'"
	}
}

type indexSpec struct {
	name    string
	columns string
}

// Index definitions contain only static model identifiers and sort directions.
// A concurrent migration can create an index after HasIndex returns false.
func createIndexes(db *gorm.DB, table string, indexes []indexSpec) error {
	for _, spec := range indexes {
		prefix := "CREATE INDEX IF NOT EXISTS "

		suffix := ""
		switch db.Name() {
		case "mysql":
			if db.Migrator().HasIndex(table, spec.name) {
				continue
			}

			prefix = "CREATE INDEX "
		case "postgres":
			if table == "logs" {
				suffix = " INCLUDE (code)"
			}

			if spec.name == "idx_summary_minute_minute_ts" {
				prefix = "CREATE INDEX CONCURRENTLY IF NOT EXISTS "
			}
		}

		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		statement := prefix + spec.name + " ON " + table + " (" + spec.columns + ")" + suffix
		if err := db.Exec(statement).Error; err != nil {
			var sqlErr *driver.MySQLError
			if errors.As(err, &sqlErr) && sqlErr.Number == 1061 {
				continue
			}

			return err
		}
	}

	return nil
}

// updateReturning updates one row selected by immutable keys. MySQL holds
// the update lock until the read completes, before callers publish cache changes.
func updateReturning(
	query *gorm.DB,
	dest, values any,
	fields []string,
	columns ...string,
) *gorm.DB {
	write := func(tx *gorm.DB) *gorm.DB {
		tx = tx.Model(dest)
		if fields != nil {
			tx = tx.Select(fields)
		}

		return tx.Updates(values)
	}
	if query.Name() != "mysql" {
		returning := clause.Returning{}
		for _, column := range columns {
			returning.Columns = append(returning.Columns, clause.Column{Name: column})
		}

		return write(query.Clauses(returning))
	}

	result := query.Session(&gorm.Session{})
	err := query.Transaction(func(tx *gorm.DB) error {
		result = write(tx)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}

		if len(columns) > 0 {
			tx = tx.Select(columns)
		}

		return tx.Take(dest).Error
	})
	result.Error = err

	return result
}

// MySQL disallows LIMIT directly in an IN subquery and needs a derived
// table when deleting from the same table.
func limitedIDs(query *gorm.DB) *gorm.DB {
	if query.Name() == "mysql" {
		return query.Session(&gorm.Session{NewDB: true}).
			Table("(?) AS expired_rows", query).
			Select("id")
	}

	return query
}
