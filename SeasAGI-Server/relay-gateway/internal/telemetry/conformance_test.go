package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestGenAIOTLPConformance verifies that a gen_ai-annotated span serializes into
// the OTLP/JSON envelope with the expected attribute keys and without leaking
// sensitive keys.
func TestGenAIOTLPConformance(t *testing.T) {
	attrs := BuildGenAIAttributes(GenAIEvent{
		Provider:      "openai",
		RequestModel:  "gpt-4o",
		ResponseModel: "gpt-4o",
		InputTokens:   10,
		OutputTokens:  5,
		TTFTMs:        120,
		TPS:           30,
	})
	span := Span{
		TraceID:    "trace-1",
		SpanID:     "span-1",
		Name:       "gateway.request",
		Start:      time.Now().Add(-time.Second),
		End:        time.Now(),
		Attributes: attrs,
	}

	body, err := json.Marshal(buildPayload("seasagi-relay-gateway", span))
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	payload := string(body)

	for _, key := range []string{
		AttrGenAISystem,
		AttrGenAIRequestModel,
		AttrGenAIUsageInputTokens,
		AttrGenAIUsageOutputTokens,
	} {
		if !strings.Contains(payload, key) {
			t.Errorf("conformance: payload missing %q", key)
		}
	}
	lower := strings.ToLower(payload)
	for _, bad := range []string{"authorization", "api_key", "cookie", "password", "secret"} {
		if strings.Contains(lower, bad) {
			t.Errorf("conformance: payload leaked sensitive token %q", bad)
		}
	}
}
