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

// After a successful delivery the queue is emptied and flushed as empty.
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

// A failed delivery keeps the record with backoff; it still survives a process restart.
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

	// Simulate a restart: a new instance loads from disk and must recover pending events.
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

// Enqueuing the same request_id twice keeps a single record (local protection in front of platform-side idempotency).
func TestOutboxDedupesRequestID(t *testing.T) {
	o := NewOutbox("", func(Event) bool { return true })
	o.Enqueue(testEvent("r1"))
	o.Enqueue(testEvent("r1"))
	if o.Pending() != 1 {
		t.Fatalf("pending = %d, want 1", o.Pending())
	}
}

// Events with missing required fields are not enqueued, so they cannot clog the queue and fail forever.
func TestOutboxRejectsInvalidEvents(t *testing.T) {
	o := NewOutbox("", func(Event) bool { return true })
	o.Enqueue(Event{RequestID: "r1"})
	if o.Pending() != 0 {
		t.Fatalf("invalid event must not be queued, pending=%d", o.Pending())
	}
}

// Discard after the maximum attempts so bad data does not pile up indefinitely.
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

// Status code classification: 2xx success; 401/403/429/5xx retryable; other 4xx dropped permanently.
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

// Once the outbox is initialized, ReportAsync persists first and the worker delivers later.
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
