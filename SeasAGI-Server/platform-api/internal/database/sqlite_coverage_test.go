package database

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/timeutil"
)

// closedConn 返回一个已经关闭的 *sql.DB，用于模拟连接不可用的错误路径。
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

// Path/Reader 必须返回当前数据库路径，并在读连接池缺失时回退到主连接。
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

// Init 传入空路径时应回退到用户主目录下的 .seasagi 目录。
func TestInitEmptyPathUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := Init(""); err != nil {
		t.Fatalf("init with empty path failed: %v", err)
	}
	t.Cleanup(Close)

	want := filepath.Join(home, ".seasagi", "platform-api.db")
	if got := Path(); got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
}

// 读取迁移列表：正常路径按时间排序，查询失败时返回错误。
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

	// 查询错误分支：用一个已关闭的连接替换全局 DB。
	saved := DB
	DB = closedConn(t)
	if _, err := ListMigrations(); err == nil {
		t.Fatal("expected error when DB is closed")
	}
	DB = saved
}

// Checkpoint 在 DB 为 nil 时直接返回，在正常连接上可成功执行。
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

// PurgeTraceRecordsBefore 在 DB 为 nil 时返回 0，在执行失败时返回错误。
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

// Init 打开连接失败时的错误路径（写连接池 / 读连接池）。
func TestInitOpenErrors(t *testing.T) {
	orig := openSQLiteFunc
	t.Cleanup(func() { openSQLiteFunc = orig })

	// 写连接池打开失败。
	openSQLiteFunc = func(string) (*sql.DB, error) {
		return nil, errors.New("open boom")
	}
	if err := Init(filepath.Join(t.TempDir(), "w.db")); err == nil {
		t.Fatal("expected init to fail when write pool cannot open")
	}

	// 写连接池成功、读连接池打开失败。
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

// 迁移失败时 Init 返回错误（预置一个与迁移不兼容的 usage_records 表）。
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

// 再次迁移应是幂等的：所有迁移已应用时走 continue 分支。
func TestMigrateIdempotent(t *testing.T) {
	initTempDB(t)
	if err := migrate(); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}
}

// 迁移语句执行失败时返回错误，并触发事务回滚。
func TestMigrateStatementFailure(t *testing.T) {
	initTempDB(t)
	// 删除某个已应用版本，让它的 ALTER ... ADD COLUMN 再次执行并因重复列而失败。
	if _, err := DB.Exec(`DELETE FROM schema_migrations WHERE version = ?`, "2026-11-15-030-usage-idempotency"); err != nil {
		t.Fatalf("delete migration record failed: %v", err)
	}
	if err := migrate(); err == nil {
		t.Fatal("expected migrate to fail when re-applying a non-idempotent statement")
	}
}

// migrate 创建 schema_migrations 表失败时的错误路径。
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

// 写入迁移版本记录失败时的错误路径（schema_migrations 带额外 NOT NULL 列）。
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

// ensureQueryIndexes 的查询失败与建索引失败路径。
func TestEnsureQueryIndexesErrors(t *testing.T) {
	initTempDB(t)

	// 建索引失败：invoices 表缺少索引所需列。
	if _, err := DB.Exec(`CREATE TABLE invoices (invoice_id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create invoices failed: %v", err)
	}
	if err := ensureQueryIndexes(DB); err == nil {
		t.Fatal("expected create index to fail on incomplete invoices table")
	}

	// 查询失败：使用已关闭的连接。
	if err := ensureQueryIndexes(closedConn(t)); err == nil {
		t.Fatal("expected query error on closed connection")
	}
}

// 关闭清理应能安全处理 nil 连接。
func TestCloseNil(t *testing.T) {
	Close()
	Close()
}

// StartTraceRetention: 未启用或保留期非正时直接返回。
func TestStartTraceRetentionDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: false})
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: 0})
}

// StartTraceRetention: Interval<=0 时使用默认间隔，启用后立即清理并可在取消后退出。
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

// StartTraceRetention: 定时器分支。
func TestStartTraceRetentionTickerBranch(t *testing.T) {
	initTempDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	StartTraceRetention(ctx, TraceRetentionConfig{Enabled: true, Retention: time.Hour, Interval: 5 * time.Millisecond})
	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)
}

// StartTraceRetention: 清理失败时记录错误但不退出。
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
