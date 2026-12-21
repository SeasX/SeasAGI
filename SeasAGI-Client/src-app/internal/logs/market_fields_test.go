package logs

import (
	"os"
	"strings"
	"testing"
)

// P0 reconciliation: the market attribution fields and the locally
// retained request body must survive the JSON store round-trip, so a
// later session can still join a call to its grant and relay request.
func TestRequestLogMarketFieldsPersist(t *testing.T) {
	s := newTestService(t)
	body := `{"model":"test-model","messages":[{"role":"user","content":"hello"}]}`
	if err := s.RecordLog(RequestLog{
		RequestID:        "req_1",
		LogicalModelName: "test-model",
		Status:           "success",
		GrantID:          "grt_1",
		RelayRequestID:   "grt_1:abc123",
		RequestBody:      body,
	}); err != nil {
		t.Fatalf("RecordLog: %v", err)
	}

	got, err := s.ListLogs(10, 0)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].GrantID != "grt_1" || got[0].RelayRequestID != "grt_1:abc123" {
		t.Fatalf("attribution lost in memory: %+v", got[0])
	}
	if got[0].RequestBody != body || got[0].RequestBodyTruncated {
		t.Fatalf("request body not retained: %q truncated=%v", got[0].RequestBody, got[0].RequestBodyTruncated)
	}

	// The on-disk line must carry the fields under their JSON names.
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		t.Fatalf("read store: %v", err)
	}
	for _, want := range []string{`"grant_id":"grt_1"`, `"relay_request_id":"grt_1:abc123"`, `"request_body":`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("store line missing %s: %s", want, raw)
		}
	}

	// Reload from disk: a fresh service over the same file must see
	// the same attribution.
	s2 := &Service{logs: make([]RequestLog, 0, 8), filePath: s.filePath}
	s2.loadFromDisk()
	reloaded, err := s2.ListLogs(10, 0)
	if err != nil {
		t.Fatalf("reloaded ListLogs: %v", err)
	}
	if len(reloaded) != 1 || reloaded[0].GrantID != "grt_1" || reloaded[0].RelayRequestID != "grt_1:abc123" || reloaded[0].RequestBody != body {
		t.Fatalf("attribution lost after reload: %+v", reloaded)
	}
}
