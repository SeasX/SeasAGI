package usage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func testEvent(id string) Event {
	return Event{
		RequestID:  id,
		UserID:     "u1",
		ChannelID:  "c1",
		Model:      "gpt-4o-mini",
		Capability: "chat",
		StatusCode: 200,
	}
}

// 投递成功后队列清空并落盘为空。
func TestOutboxDeliversAndClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-outbox.jsonl")
	var delivered []string
	o := NewOutbox(path, func(ev Event) bool {
		delivered = append(delivered, ev.RequestID)
		return true
	})
	o.Enqueue(testEvent("r1"))
	o.Enqueue(testEvent("r2"))
	if o.Pending() != 2 {
		t.Fatalf("pending = %d, want 2", o.Pending())
	}
	if n := o.DrainOnce(time.Now().UTC()); n != 2 {
		t.Fatalf("delivered = %d, want 2", n)
	}
	if o.Pending() != 0 {
		t.Fatalf("pending after drain = %d", o.Pending())
	}
	if len(delivered) != 2 {
		t.Fatalf("delivered events = %v", delivered)
	}

	recovered := NewOutbox(path, func(Event) bool { return true })
	if err := recovered.load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if recovered.Pending() != 0 {
		t.Fatalf("delivered events must not be recovered, got %d", recovered.Pending())
	}
}

// 投递失败保留记录并退避；进程重启后仍能恢复。
func TestOutboxRetriesAndRecoversAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-outbox.jsonl")
	o := NewOutbox(path, func(Event) bool { return false })
	o.Enqueue(testEvent("r1"))

	now := time.Now().UTC()
	o.DrainOnce(now)
	if o.Pending() != 1 {
		t.Fatalf("failed event must stay queued, pending=%d", o.Pending())
	}
	o.mu.Lock()
	if o.records[0].Attempts != 1 || !o.records[0].NextAt.After(now) {
		t.Fatalf("unexpected retry state: %+v", o.records[0])
	}
	o.mu.Unlock()

	// 模拟重启：新实例从磁盘加载，必须恢复待投递事件。
	recovered := NewOutbox(path, func(Event) bool { return false })
	if err := recovered.load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if recovered.Pending() != 1 {
		t.Fatalf("recovered pending = %d, want 1", recovered.Pending())
	}
	if n := recovered.DrainOnce(now); n != 0 {
		t.Fatalf("backed-off event must not be retried immediately, delivered=%d", n)
	}
	if n := recovered.DrainOnce(now.Add(2 * time.Minute)); n != 0 {
		t.Fatalf("failed event must not be counted as delivered")
	}
}

// 同一 request_id 重复入队只保留一条（平台侧幂等的本地前置保护）。
func TestOutboxDedupesRequestID(t *testing.T) {
	o := NewOutbox("", func(Event) bool { return true })
	o.Enqueue(testEvent("r1"))
	o.Enqueue(testEvent("r1"))
	if o.Pending() != 1 {
		t.Fatalf("pending = %d, want 1", o.Pending())
	}
}

// 必填字段不全的事件不入队，避免占满队列且永远投递失败。
func TestOutboxRejectsInvalidEvents(t *testing.T) {
	o := NewOutbox("", func(Event) bool { return true })
	o.Enqueue(Event{RequestID: "r1"})
	if o.Pending() != 0 {
		t.Fatalf("invalid event must not be queued, pending=%d", o.Pending())
	}
}

// 超过最大尝试次数后丢弃，避免坏数据无限堆积。
func TestOutboxDropsAfterMaxAttempts(t *testing.T) {
	o := NewOutbox("", func(Event) bool { return false })
	o.maxAttempts = 2
	o.Enqueue(testEvent("r1"))

	now := time.Now().UTC()
	o.DrainOnce(now)
	if o.Pending() != 1 {
		t.Fatalf("first failure should keep record, pending=%d", o.Pending())
	}
	o.DrainOnce(now.Add(time.Hour))
	if o.Pending() != 0 {
		t.Fatalf("record must be dropped after max attempts, pending=%d", o.Pending())
	}
}

// 状态码分类：2xx 成功；401/403/429/5xx 可重试；其它 4xx 永久丢弃。
func TestPostEventStatusClassification(t *testing.T) {
	t.Setenv("INTERNAL_API_TOKEN", "tok")
	cases := []struct {
		status  int
		removed bool
	}{
		{http.StatusOK, true},
		{http.StatusBadRequest, true},
		{http.StatusUnauthorized, false},
		{http.StatusForbidden, false},
		{http.StatusTooManyRequests, false},
		{http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))
		t.Setenv("PLATFORM_API_URL", srv.URL)
		if got := postEvent(testEvent("r1"), "tok"); got != tc.removed {
			t.Fatalf("status %d: removed=%v, want %v", tc.status, got, tc.removed)
		}
		srv.Close()
	}
}

// 初始化 outbox 后，ReportAsync 先落盘再由 worker 投递。
func TestReportAsyncUsesOutboxWhenInitialized(t *testing.T) {
	received := make(chan Event, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var ev Event
		_ = json.Unmarshal(raw, &ev)
		received <- ev
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("INTERNAL_API_TOKEN", "tok")

	InitOutbox(filepath.Join(t.TempDir(), "usage-outbox.jsonl"))
	t.Cleanup(CloseOutbox)

	ReportAsync(testEvent("trace-outbox"))
	select {
	case ev := <-received:
		if ev.RequestID != "trace-outbox" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("outbox worker did not deliver within 2s")
	}
	if !waitFor(t, func() bool { return PendingUsageCount() == 0 }) {
		t.Fatalf("pending should drain to 0, got %d", PendingUsageCount())
	}
}
