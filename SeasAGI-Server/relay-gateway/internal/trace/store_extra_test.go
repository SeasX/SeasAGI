package trace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/timeutil"
)

// resetStoreForInit 临时重置全局 store / storeOnce，使 InitStore 的错误分支可被测试。
// 测试结束后恢复原始 store，并把 storeOnce 标记为已完成，避免重复初始化后台写协程。
func resetStoreForInit(t *testing.T) {
	t.Helper()
	orig := store
	t.Cleanup(func() {
		store = orig
		storeOnce = sync.Once{}
		storeOnce.Do(func() {})
	})
	store = nil
	storeOnce = sync.Once{}
}

// newManualStore 基于共享测试库启动一个独立的 TraceStore 与其写协程。
func newManualStore(t *testing.T) *TraceStore {
	t.Helper()
	if testStore == nil || testStore.db == nil {
		t.Fatal("测试库未初始化")
	}
	s := &TraceStore{
		db:   testStore.db,
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go s.writeLoop()
	return s
}

func TestInitStoreOpenError(t *testing.T) {
	resetStoreForInit(t)
	orig := openSQLiteFn
	t.Cleanup(func() { openSQLiteFn = orig })
	openSQLiteFn = func(string) (*sql.DB, error) { return nil, errors.New("open failed") }

	InitStore(filepath.Join(t.TempDir(), "x.db"))
	if store != nil {
		t.Fatal("底层打开失败时 store 必须保持 nil")
	}
}

func TestInitStoreSchemaError(t *testing.T) {
	resetStoreForInit(t)
	// 目录不存在时 sql.Open 本身延迟成功，但建表语句会失败。
	InitStore(filepath.Join(t.TempDir(), "missing-dir", "x.db"))
	if store != nil {
		t.Fatal("建表失败时 store 必须保持 nil")
	}
}

func TestNilStoreMethods(t *testing.T) {
	var s *TraceStore

	s.Insert(Record{TraceID: "nil-insert"})

	if err := s.Flush(); err != nil {
		t.Fatalf("nil store Flush 应返回 nil, got %v", err)
	}
	if _, err := s.QueryByTraceID("x"); err != sql.ErrNoRows {
		t.Fatalf("nil store QueryByTraceID 应返回 ErrNoRows, got %v", err)
	}
	if recs, err := s.QueryByUserID("u", 0); err != nil || recs != nil {
		t.Fatalf("nil store QueryByUserID = (%v, %v)", recs, err)
	}
	if recs, err := s.QueryByDeviceID("d", 0); err != nil || recs != nil {
		t.Fatalf("nil store QueryByDeviceID = (%v, %v)", recs, err)
	}
	if recs, err := s.QueryRecent(0); err != nil || recs != nil {
		t.Fatalf("nil store QueryRecent = (%v, %v)", recs, err)
	}
	if n, err := s.PurgeBefore(time.Now()); err != nil || n != 0 {
		t.Fatalf("nil store PurgeBefore = (%d, %v)", n, err)
	}

	// Close on nil 必须安全返回。
	s.Close()
}

func TestQueryDefaultLimits(t *testing.T) {
	if _, err := testStore.QueryByUserID("no-such-user", 0); err != nil {
		t.Fatalf("QueryByUserID limit<=0 失败: %v", err)
	}
	if _, err := testStore.QueryByDeviceID("no-such-device", 0); err != nil {
		t.Fatalf("QueryByDeviceID limit<=0 失败: %v", err)
	}
	if _, err := testStore.QueryRecent(0); err != nil {
		t.Fatalf("QueryRecent limit<=0 失败: %v", err)
	}
}

// 关闭底层连接后，各查询与清理必须返回错误而非 panic。
func TestQueryMethodsOnClosedDB(t *testing.T) {
	db, err := openSQLite(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = db.Close()
	s := &TraceStore{db: db}

	if _, err := s.QueryByTraceID("x"); err == nil {
		t.Fatal("QueryByTraceID 应返回错误")
	}
	if _, err := s.QueryByUserID("u", 10); err == nil {
		t.Fatal("QueryByUserID 应返回错误")
	}
	if _, err := s.QueryByDeviceID("d", 10); err == nil {
		t.Fatal("QueryByDeviceID 应返回错误")
	}
	if _, err := s.QueryRecent(10); err == nil {
		t.Fatal("QueryRecent 应返回错误")
	}
	if _, err := s.PurgeBefore(time.Now()); err == nil {
		t.Fatal("PurgeBefore 应返回错误")
	}
}

// 扫描失败的行应被跳过而不影响整批结果。
func TestScanRecordsSkipsBadRow(t *testing.T) {
	const uid = "user-scan-bad"
	if _, err := testStore.db.Exec(`INSERT OR REPLACE INTO trace_records
		(trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"test-scan-bad", uid, "d", "default", "c", "m", "GET", "/x", "not-an-int", 0, "ip", timeutil.NowSQLite()); err != nil {
		t.Fatalf("seed bad row: %v", err)
	}

	got, err := testStore.QueryByUserID(uid, 10)
	if err != nil {
		t.Fatalf("QueryByUserID: %v", err)
	}
	for _, r := range got {
		if r.TraceID == "test-scan-bad" {
			t.Fatal("非法行应被 scanRecords 跳过")
		}
	}
}

// 定时器路径：达到批处理窗口后由 ticker 触发落库。
func TestWriteLoopTickerFlush(t *testing.T) {
	s := newManualStore(t)
	defer s.Close()

	traceID := fmt.Sprintf("test-ticker-%d", time.Now().UnixNano())
	s.Insert(Record{TraceID: traceID, CreatedAt: timeutil.NowSQLite()})

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := testStore.QueryByTraceID(traceID); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ticker 未能落库记录 %s", traceID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 批满路径：达到 traceBatchSize 后立即唤醒写协程。
func TestInsertBatchWakesWriter(t *testing.T) {
	s := newManualStore(t)
	defer s.Close()

	prefix := fmt.Sprintf("test-wake-%d", time.Now().UnixNano())
	for i := 0; i < traceBatchSize; i++ {
		s.Insert(Record{TraceID: fmt.Sprintf("%s-%d", prefix, i), CreatedAt: timeutil.NowSQLite()})
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		var n int
		if err := testStore.db.QueryRow(`SELECT COUNT(*) FROM trace_records WHERE trace_id LIKE ?`, prefix+"-%").Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		if n >= traceBatchSize {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("批满后仅落库 %d/%d 条", n, traceBatchSize)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// 写协程在落库失败（连接已关闭）时只记录日志，不应退出或 panic。
func TestWriteLoopFlushErrors(t *testing.T) {
	db, err := openSQLite(filepath.Join(t.TempDir(), "err.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = db.Close()

	s := &TraceStore{
		db:   db,
		wake: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go s.writeLoop()

	for i := 0; i < traceBatchSize; i++ {
		s.Insert(Record{TraceID: fmt.Sprintf("err-%d", i)})
	}
	// 覆盖 wake 与 ticker 两条失败日志分支。
	time.Sleep(300 * time.Millisecond)
	s.Close()
}

// Close 必须将缓冲记录刷盘，且重复调用是幂等的。
func TestCloseFlushesAndIsIdempotent(t *testing.T) {
	s := newManualStore(t)

	traceID := fmt.Sprintf("test-close-%d", time.Now().UnixNano())
	s.Insert(Record{TraceID: traceID, CreatedAt: timeutil.NowSQLite()})
	s.Close()

	if _, err := testStore.QueryByTraceID(traceID); err != nil {
		t.Fatalf("Close 应刷盘缓冲记录: %v", err)
	}
	// 第二次调用通过已关闭的 stop 通道直接返回。
	s.Close()
}

// 显式 Interval<=0 时回退为默认清理间隔。
func TestStartRetentionDefaultInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	StartRetention(ctx, testStore, RetentionConfig{Enabled: true, Retention: time.Hour, Interval: 0})
	cancel()
}

// 清理失败时仅记录错误日志。
func TestStartRetentionPurgeError(t *testing.T) {
	db, err := openSQLite(filepath.Join(t.TempDir(), "retention-err.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = db.Close()
	s := &TraceStore{db: db}

	ctx, cancel := context.WithCancel(context.Background())
	StartRetention(ctx, s, RetentionConfig{Enabled: true, Retention: time.Hour, Interval: time.Hour})
	cancel()
}
