package common

import (
	"github.com/labring/aiproxy/core/common/env"
)

var UsingSQLite = false

var (
	SQLitePath        = env.String("SQLITE_PATH", "aiproxy.db")
	SQLiteBusyTimeout = env.Int64("SQLITE_BUSY_TIMEOUT", 3000)
	// SQLiteJournalMode is the journal mode of the SQLite database: WAL, which
	// lets readers and the writer work at the same time, or one of DELETE,
	// TRUNCATE, PERSIST and MEMORY.
	SQLiteJournalMode = env.String("SQLITE_JOURNAL_MODE", "WAL")
)
