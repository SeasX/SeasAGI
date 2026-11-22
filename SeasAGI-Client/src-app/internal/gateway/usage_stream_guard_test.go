package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	streamToolCallChunk1 = "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"key\\\":\\\"AKIA\"}}]}}]}\n\n"
	streamToolCallChunk2 = "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"SECRET\\\"}\"}}]}}]}\n\n"
	streamToolCallFinish = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"
	streamToolCallDone   = "data: [DONE]\n\n"
)

func writeChunks(t *testing.T, c *usageCapture, chunks ...string) {
	t.Helper()
	for _, chunk := range chunks {
		if _, err := c.Write([]byte(chunk)); err != nil {
			t.Fatalf("write failed: %v", err)
		}
	}
}

// A violating tool call must be held until the verdict and replaced, never forwarded.
func TestStreamToolCallHeldAndBlocked(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newUsageCapture(rec, true)
	c.setStreamGuard(func(args string) bool { return strings.Contains(args, "AKIA") })

	writeChunks(t, c, streamToolCallChunk1, streamToolCallChunk2, streamToolCallFinish, streamToolCallDone)

	body := rec.Body.String()
	if strings.Contains(body, "AKIA") {
		t.Fatalf("blocked tool call leaked to caller: %q", body)
	}
	if !strings.Contains(body, "guardrail_blocked") {
		t.Fatalf("expected guardrail_blocked event, got %q", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("expected stream termination after block, got %q", body)
	}
}

// A clean tool call is released once the verdict passes and stays byte-compatible with the upstream stream.
func TestStreamToolCallReleasedWhenClean(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newUsageCapture(rec, true)
	c.setStreamGuard(func(args string) bool { return strings.Contains(args, "blocked") })

	writeChunks(t, c, streamToolCallChunk1, streamToolCallChunk2, streamToolCallFinish, streamToolCallDone)

	body := rec.Body.String()
	if !strings.Contains(body, "AKIA") || !strings.Contains(body, "SECRET") {
		t.Fatalf("clean tool call must be forwarded, got %q", body)
	}
	if strings.Contains(body, "guardrail_blocked") {
		t.Fatalf("clean tool call must not be blocked: %q", body)
	}
	// The tool-call deltas must be released before the finish chunk.
	if strings.Index(body, "AKIA") > strings.Index(body, "finish_reason") {
		t.Fatalf("tool call must be released before finish_reason: %q", body)
	}
}

func TestStreamNonToolCallChunksPassThrough(t *testing.T) {
	rec := httptest.NewRecorder()
	c := newUsageCapture(rec, true)
	c.setStreamGuard(func(string) bool { return true })

	writeChunks(t, c, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n", streamToolCallDone)

	body := rec.Body.String()
	if !strings.Contains(body, "\"content\":\"hi\"") {
		t.Fatalf("plain content chunk must pass through, got %q", body)
	}
	if strings.Contains(body, "guardrail_blocked") {
		t.Fatalf("no tool call, no block expected: %q", body)
	}
}
