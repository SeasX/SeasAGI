//go:build !cgo

package trace

import (
	"database/sql"

	_ "modernc.org/sqlite"
)

func openSQLite(dbPath string) (*sql.DB, error) {
	// WAL + synchronous=NORMAL: no per-transaction fsync on batch commit, balancing throughput and crash consistency
	// (application crashes do not lose committed data; only extreme power loss may lose the last batch).
	return sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
}
