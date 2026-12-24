//nolint:testpackage
package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/common"
	"github.com/stretchr/testify/require"
)

func TestMySQLConfig(t *testing.T) {
	cfg, err := mysqlConfig(
		"mysql://app%40tenant:p%40ss%2Fword@[::1]:2881/db?timeout=2s&charset=utf8mb4",
	)
	require.NoError(t, err)
	require.Equal(t, "app@tenant", cfg.User)
	require.Equal(t, "p@ss/word", cfg.Passwd)
	require.Equal(t, "[::1]:2881", cfg.Addr)
	require.Equal(t, "db", cfg.DBName)
	require.Equal(t, 2*time.Second, cfg.Timeout)

	for _, dsn := range []string{"mysql://user:pass@host/db", "mysql://user:pass@tcp(host:3306)/db", "user:pass@tcp(host:3306)/db"} {
		cfg, err := mysqlConfig(dsn)
		require.NoError(t, err)
		require.Equal(t, "host:3306", cfg.Addr)
		require.Equal(t, "db", cfg.DBName)
	}
}

func TestChooseDBRejectsUnknownOrIncompleteDSN(t *testing.T) {
	old := common.SQLitePath
	common.SQLitePath = filepath.Join(t.TempDir(), "unused.db")
	t.Cleanup(func() { common.SQLitePath = old })

	for _, name := range []string{"SQL_DSN", "LOG_SQL_DSN"} {
		for _, dsn := range []string{"other://user:secret@host/db", "mysql://user:secret@host", "mysql://user:secret@/db", "mysql://user:secret@host/db?timeout=invalid", "mysql://user:secret@host/db#fragment"} {
			t.Setenv(name, dsn)
			db, err := chooseDB(name)
			require.Error(t, err)
			require.Nil(t, db)
			require.NotContains(t, err.Error(), "secret")
			require.NoFileExists(t, common.SQLitePath)
		}
	}
}
