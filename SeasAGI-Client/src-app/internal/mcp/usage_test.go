package mcp

import (
	"errors"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

type recordedToolCall struct {
	server     string
	tool       string
	durationMs int64
	isError    bool
}

func newRecordingRouter() (*Router, *[]recordedToolCall) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))
	got := make([]recordedToolCall, 0)
	router.SetUsageRecorder(func(server, tool string, durationMs int64, isError bool) {
		got = append(got, recordedToolCall{server: server, tool: tool, durationMs: durationMs, isError: isError})
	})
	return router, &got
}

func TestCallToolInvokesUsageRecorder(t *testing.T) {
	router, recorded := newRecordingRouter()

	if err := router.CallTool("srv", "echo", func() error {
		time.Sleep(2 * time.Millisecond)
		return nil
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := router.CallTool("srv", "echo", func() error {
		return errors.New("boom")
	}); err == nil {
		t.Fatal("expected the handler error to propagate")
	}

	calls := *recorded
	if len(calls) != 2 {
		t.Fatalf("expected 2 recorder invocations, got %d", len(calls))
	}
	for i, call := range calls {
		if call.server != "srv" || call.tool != "echo" {
			t.Fatalf("call %d: unexpected server/tool %q/%q", i, call.server, call.tool)
		}
		if call.durationMs < 0 {
			t.Fatalf("call %d: duration must be non-negative, got %d", i, call.durationMs)
		}
	}
	if calls[0].durationMs < 1 {
		t.Fatalf("expected the sleeping call to report a non-zero duration, got %d", calls[0].durationMs)
	}
	if calls[0].isError {
		t.Fatal("successful call must be reported with isError=false")
	}
	if !calls[1].isError {
		t.Fatal("failed call must be reported with isError=true")
	}
}

func TestCallToolWithoutUsageRecorderDoesNotPanic(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))

	if err := router.CallTool("srv", "echo", func() error { return nil }); err != nil {
		t.Fatalf("unexpected error without a recorder: %v", err)
	}
	if err := router.CallTool("srv", "echo", func() error { return errors.New("boom") }); err == nil {
		t.Fatal("expected the handler error to propagate")
	}
}

type fakeUsageRecorder struct {
	details []usage.UsageDetail
}

func (f *fakeUsageRecorder) RecordUsageV2(detail usage.UsageDetail) float64 {
	f.details = append(f.details, detail)
	return 0
}

func TestUsageServiceRecorderBridgesToolCalls(t *testing.T) {
	svc := &fakeUsageRecorder{}
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))
	router.SetUsageRecorder(UsageServiceRecorder(svc))

	if err := router.CallTool("srv", "echo", func() error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(svc.details) != 1 {
		t.Fatalf("expected 1 usage record, got %d", len(svc.details))
	}
	detail := svc.details[0]
	if detail.Model != "mcp:srv__echo" {
		t.Fatalf("model = %q, want mcp:srv__echo", detail.Model)
	}
	if detail.ChannelID != "mcp:srv" || detail.ChannelName != "srv" {
		t.Fatalf("unexpected channel attribution: %q/%q", detail.ChannelID, detail.ChannelName)
	}
	if detail.LatencyMs < 0 {
		t.Fatalf("latency must be non-negative, got %d", detail.LatencyMs)
	}
}

func TestUsageServiceRecorderNil(t *testing.T) {
	if rec := UsageServiceRecorder(nil); rec != nil {
		t.Fatal("expected a nil recorder for a nil service")
	}
}
