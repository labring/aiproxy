//nolint:testpackage
package model

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/common"
	"github.com/stretchr/testify/require"
)

// The database is opened in write-ahead logging, which lets readers and the
// writer work at the same time, unless another journal mode is configured.
func TestOpenSQLiteJournalMode(t *testing.T) {
	previous := common.SQLiteJournalMode
	t.Cleanup(func() { common.SQLiteJournalMode = previous })

	// An unknown mode leaves the journal mode of the database as it is.
	for mode, want := range map[string]string{
		"":       "wal",
		"wal":    "wal",
		"DELETE": "delete",
		"other":  "delete",
	} {
		t.Run(mode, func(t *testing.T) {
			common.SQLiteJournalMode = mode

			db, err := OpenSQLite(filepath.Join(t.TempDir(), "journal.db"))
			require.NoError(t, err)

			t.Cleanup(func() {
				sqlDB, err := db.DB()
				require.NoError(t, err)
				require.NoError(t, sqlDB.Close())
			})

			var got string

			require.NoError(t, db.Raw("PRAGMA journal_mode").Scan(&got).Error)
			require.Equal(t, want, strings.ToLower(got))
		})
	}
}
