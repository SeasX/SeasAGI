package logs

import (
	"os"
	"strings"
	"testing"
)

func TestRecordLogRedactsFreeTextBeforePersisting(t *testing.T) {
	s := newTestService(t)
	errMsg := "upstream rejected key sk-proj-abcdefgh1234567890 for user zhang.san@example.com"
	if err := s.RecordLog(RequestLog{
		RequestID:    "r-redact",
		ErrorMessage: &errMsg,
		RouteTrace:   "retry with Bearer abcdefgh12345678 via channel",
		RouteSteps: []RouteStep{
			{ChannelID: "c1", Status: "error", Error: "call 13812345678 for help"},
		},
	}); err != nil {
		t.Fatalf("RecordLog: %v", err)
	}

	got, err := s.ListLogs(0, 0)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	rec := got[0]
	if rec.ErrorMessage == nil || strings.Contains(*rec.ErrorMessage, "sk-proj-") || strings.Contains(*rec.ErrorMessage, "zhang.san@") {
		t.Fatalf("ErrorMessage not redacted: %v", rec.ErrorMessage)
	}
	if strings.Contains(rec.RouteTrace, "abcdefgh12345678") {
		t.Fatalf("RouteTrace not redacted: %q", rec.RouteTrace)
	}
	if strings.Contains(rec.RouteSteps[0].Error, "13812345678") {
		t.Fatalf("RouteSteps error not redacted: %q", rec.RouteSteps[0].Error)
	}

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		t.Fatalf("read persisted log: %v", err)
	}
	for _, banned := range []string{"sk-proj-abcdefgh1234567890", "zhang.san@example.com", "13812345678", "abcdefgh12345678"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("persisted log file still contains %q", banned)
		}
	}
	// The hash chain must verify over the redacted records (-1 = intact).
	if idx := s.VerifyIntegrity(); idx != -1 {
		t.Fatalf("VerifyIntegrity failed at record %d after redaction", idx)
	}
}
