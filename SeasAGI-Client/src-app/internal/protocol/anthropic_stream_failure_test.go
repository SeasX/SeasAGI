package protocol

import (
	"io"
	"strings"
	"testing"
)

// An Anthropic in-stream error must surface as a read error, never as a synthesized "stop" finish.
func TestAnthropicStreamErrorEventBecomesReadError(t *testing.T) {
	upstream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[],\"usage\":{\"input_tokens\":3}}}\n\n" +
		"event: ping\ndata: {\"type\":\"ping\"}\n\n" +
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n"
	out, err := io.ReadAll(AnthropicStreamToOpenAI(io.NopCloser(strings.NewReader(upstream)), "m"))
	if err == nil || !strings.Contains(err.Error(), "overloaded_error") {
		t.Fatalf("expected an overloaded_error read error, got err=%v out=%q", err, out)
	}
	if strings.Contains(string(out), "finish_reason") {
		t.Fatalf("a failed stream must not report a finish reason: %q", out)
	}
}

// A stream that closes before any output or stop reason is truncated, not an empty answer.
func TestAnthropicStreamTruncatedBeforeOutputHasNoFinish(t *testing.T) {
	upstream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}\n\n"
	out, err := io.ReadAll(AnthropicStreamToOpenAI(io.NopCloser(strings.NewReader(upstream)), "m"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("truncated stream must produce no chunks, got %q", out)
	}
}

// A legitimately empty answer (stop reason, no content) still completes normally.
func TestAnthropicStreamEmptyAnswerStillFinishes(t *testing.T) {
	upstream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[]}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":0}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	out, err := io.ReadAll(AnthropicStreamToOpenAI(io.NopCloser(strings.NewReader(upstream)), "m"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), `"finish_reason":"stop"`) || !strings.Contains(string(out), "[DONE]") {
		t.Fatalf("empty answer must still finish with stop + [DONE]: %q", out)
	}
}
