package database

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/shared/timeutil"
)

// closedConn returns a closed *sql.DB used to simulate the unavailable-connection error path.
func closedConn(t *testing.T) *sql.DB {
	t.Helper()
	h, err := openSQLite(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatalf("open closed conn failed: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("close conn failed: %v", err)
	}
	return h
}

// Path/Reader must return the current database path and fall back to the main connection when the read pool is missing.
func TestPathAndReader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "path.db")
	if err := Init(p); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	t.Cleanup(Close)

	if got := Path(); got != p {
		t.Fatalf("Path() = %q, want %q", got, p)
	}
	if Reader() != ReadDB {
		t.Fatal("Reader() should return the read pool when it is initialized")
	}

	saved := ReadDB
	ReadDB = nil
	if Reader() != DB {
		t.Fatal("Reader() should fall back to DB when ReadDB is nil")
	}
	ReadDB = saved
}

// Init falls back to the .seasagi directory under the user home when given an empty path.
func TestInitEmptyPathUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	if err := Init(""); err != nil {
		t.Fatalf("init with empty path failed: %v", err)
	}
	t.Cleanup(Close)

	want := filepath.Join(home, ".seasagi", "platform-api.db")
	if got := Path(); got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
}

// Read the migration list: the happy path returns rows sorted by time, and a failing query returns an error.
func TestListMigrations(t *testing.T) {
	initTempDB(t)

	items, err := ListMigrations()
	if err != nil {
		t.Fatalf("list migrations failed: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected at least one applied migration")
	}
	for _, it := range items {
		if it["version"] == "" || it["applied_at"] == "" {
			t.Fatalf("unexpected migration entry: %#v", it)
		}
	}

	// Query error branch: replace the global DB with an already closed connection.
	saved := DB
	DB = closedConn(t)
	if _, err := ListMigrations(); err == nil {
		t.Fatal("expected error when DB is closed")
	}
	DB = saved
}

// Checkpoint returns immediately when DB is nil and succeeds on a healthy connection.
func TestCheckpoint(t *testing.T) {
	saved := DB
	DB = nil
	if err := Checkpoint(); err != nil {
		t.Fatalf("checkpoint with nil DB should succeed, got %v", err)
	}
	DB = saved

	initTempDB(t)
	if err := Checkpoint(); err != nil {
		t.Fatalf("checkpoint failed: %v", err)
	}
}

// PurgeTraceRecordsBefore returns 0 when DB is nil and an error when execution fails.
func TestPurgeTraceRecordsBeforeNilAndError(t *testing.T) {
	saved := DB
	DB = nil
	if n, err := PurgeTraceRecordsBefore(time.Now()); n != 0 || err != nil {
		t.Fatalf("purge with nil DB = (%d, %v), want (0, nil)", n, err)
	}

	DB = closedConn(t)
	if _, err := PurgeTraceRecordsBefore(time.Now()); err == nil {
		t.Fatal("expected error when DB is closed")
	}
	DB = saved
}

// Error paths for connection failures in Init (write pool / read pool).
func TestInitOpenErrors(t *testing.T) {
	orig := openSQLiteFunc
	t.Cleanup(func() { openSQLiteFunc = orig })

	// The write pool fails to open.
	openSQLiteFunc = func(string) (*sql.DB, error) {
		return nil, errors.New("open boom")
	}
	if err := Init(filepath.Join(t.TempDir(), "w.db")); err == nil {
		t.Fatal("expected init to fail when write pool cannot open")
	}

	// The write pool opens but the read pool fails to open.
	calls := 0
	openSQLiteFunc = func(p string) (*sql.DB, error) {
		calls++
		if calls == 1 {
			return openSQLite(p)
		}
		return nil, errors.New("read boom")
	}
	if err := Init(filepath.Join(t.TempDir(), "r.db")); err == nil {
		t.Fatal("expected init to fail when read pool cannot open")
	}
	t.Cleanup(Close)
}

// Init returns an error when a migration fails (with a pre-created usage_records table incompatible with the migration).
func TestInitMigrateError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.db")
	h, err := openSQLite(p)
	if err != nil {
		t.Fatalf("open raw db failed: %v", err)
	}
	if _, err := h.Exec(`CREATE TABLE usage_records (request_id TEXT)`); err != nil {
		t.Fatalf("seed incompatible table failed: %v", err)
	}
	_ = h.Close()

	if err := Init(p); err == nil {
		Close()
		t.Fatal("expected migrate failure on incompatible schema")
	}
	t.Cleanup(Close)
}

// Re-running migrations is idempotent: when all migrations are applied the continue branch is taken.
func TestMigrateIdempotent(t *testing.T) {
	initTempDB(t)
	if err := migrate(); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}
}

// A failing migration statement returns an error and triggers a transaction rollback.
func TestMigrateStatementFailure(t *testing.T) {
	initTempDB(t)
	// Delete an applied version so its ALTER ... ADD COLUMN runs again and fails on the duplicate column.
	if _, err := DB.Exec(`DELETE FROM schema_migrations WHERE version = ?`, "2026-11-15-030-usage-idempotency"); err != nil {
		t.Fatalf("delete migration record failed: %v", err)
	}
	if err := migrate(); err == nil {
		t.Fatal("expected migrate to fail when re-applying a non-idempotent statement")
	}
}

// Error path when migrate fails to create the schema_migrations table.
func TestMigrateCreateTableError(t *testing.T) {
	initTempDB(t)
	saved := DB
	DB = closedConn(t)
	if err := migrate(); err == nil {
		DB = saved
		t.Fatal("expected migrate to fail when DB is closed")
	}
	DB = saved
}

// Error path when writing a migration version record fails (schema_migrations has an extra NOT NULL column).
func TestMigrateInsertVersionError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "insert.db")
	h, err := openSQLite(p)
	if err != nil {
		t.Fatalf("open raw db failed: %v", err)
	}
	if _, err := h.Exec(`CREATE TABLE schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		extra TEXT NOT NULL
	)`); err != nil {
		t.Fatalf("seed schema_migrations failed: %v", err)
	}
	_ = h.Close()

	if err := Init(p); err == nil {
		Close()
		t.Fatal("expected insert of migration version to fail")
	}
	t.Cleanup(Close)
}

// Query and index-creation failure paths for ensureQueryIndexes.
func TestEnsureQueryIndexesErrors(t *testing.T) {
	initTempDB(t)

	// Index creation fails: the invoices table lacks a column the index needs.
	if _, err := DB.Exec(`CREATE TABLE invoices (invoice_id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create invoices failed: %v", err)
	}
	if err := ensureQueryIndexes(DB); err == nil {
		t.Fatal("expected create index to fail on incomplete invoices table")
	}

	// Query failure: use a closed connection.
	if err := ensureQueryIndexes(closedConn(t)); err == nil {
		t.Fatal("expected query error on closed connection")
	}
}

// Cleanup on close must handle a nil connection safely.
func TestCloseNil(t *testing.T) {
	Close()
	Close()
}

// StartTraceRetention: returns immediately when disabled or when the retention period is non-positive.
func TestStartTraceRetentionDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: false})
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: 0})
}

// StartTraceRetention: uses the default interval when Interval<=0, purges immediately once enabled, and exits after cancellation.
func TestStartTraceRetentionDefaultIntervalPurgesAndStops(t *testing.T) {
	initTempDB(t)

	oldAt := timeutil.FormatSQLite(time.Now().Add(-48 * time.Hour))
	if _, err := DB.Exec(`INSERT INTO trace_records (trace_id, user_id, created_at) VALUES (?, ?, ?)`, "trace-old-retention", "u1", oldAt); err != nil {
		t.Fatalf("insert trace failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: 24 * time.Hour, Interval: 0})

	var count int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM trace_records WHERE trace_id = ?`, "trace-old-retention").Scan(&count); err != nil {
		t.Fatalf("count trace failed: %v", err)
	}
	if count != 0 {
		t.Fatal("expected old trace record to be purged immediately")
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

// StartTraceRetention: the ticker branch.
func TestStartTraceRetentionTickerBranch(t *testing.T) {
	initTempDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: time.Hour, Interval: 5 * time.Millisecond})
	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)
}

// StartTraceRetention: purge failures are logged but do not stop the loop.
func TestStartTraceRetentionPurgeErrorBranch(t *testing.T) {
	initTempDB(t)
	saved := DB
	DB = closedConn(t)

	ctx, cancel := context.WithCancel(context.Background())
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: time.Hour, Interval: 0})
	cancel()
	time.Sleep(50 * time.Millisecond)

	DB = saved
}
