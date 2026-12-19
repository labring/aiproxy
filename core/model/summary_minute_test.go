//nolint:testpackage
package model

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreateSummaryMinuteIndexs_IncludesMinuteTimestampIndex(t *testing.T) {
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "summary_minute_test.db"))
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&SummaryMinute{}))

	t.Cleanup(func() {
		sqlDB, closeErr := db.DB()
		require.NoError(t, closeErr)
		require.NoError(t, sqlDB.Close())
	})

	require.NoError(t, CreateSummaryMinuteIndexs(db))
	// Idempotent on repeat startup runs.
	require.NoError(t, CreateSummaryMinuteIndexs(db))

	var count int64
	require.NoError(
		t,
		db.Raw(
			"SELECT count(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'summary_minutes' AND name = ?",
			"idx_summary_minute_minute_ts",
		).Scan(&count).Error,
	)
	require.Equal(t, int64(1), count)
}
