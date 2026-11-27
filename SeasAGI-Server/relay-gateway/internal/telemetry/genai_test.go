package telemetry

import (
	"strings"
	"testing"
)

func TestBuildGenAIAttributesNormal(t *testing.T) {
	got := BuildGenAIAttributes(GenAIEvent{
		Provider:         "openai",
		RequestModel:     "gpt-4o-mini",
		ResponseModel:    "gpt-4o-mini-2024-07-18",
		InputTokens:      120,
		OutputTokens:     45,
		TTFTMs:           210,
		FirstTextMs:      260,
		FirstReasoningMs: 80,
		TPS:              52.5,
		Retries:          1,
		ErrorType:        "rate_limit",
	})
	want := map[string]any{
		AttrGenAISystem:            "openai",
		AttrGenAIRequestModel:      "gpt-4o-mini",
		AttrGenAIResponseModel:     "gpt-4o-mini-2024-07-18",
		AttrGenAIUsageInputTokens:  int64(120),
		AttrGenAIUsageOutputTokens: int64(45),
		AttrGenAITTFTMs:            int64(210),
		AttrGenAIFirstTextMs:       int64(260),
		AttrGenAIFirstReasoningMs:  int64(80),
		AttrGenAITokensPerSecond:   52.5,
		AttrGenAIRetryCount:        1,
		AttrGenAIErrorType:         "rate_limit",
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d attributes, got %d: %+v", len(want), len(got), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("attribute %s: want %v, got %v", k, v, got[k])
		}
	}
}

func TestBuildGenAIAttributesEmpty(t *testing.T) {
	got := BuildGenAIAttributes(GenAIEvent{})
	if got == nil {
		t.Fatal("expected non-nil map")
	}
	if len(got) != 0 {
		t.Fatalf("expected no attributes for empty event, got %+v", got)
	}
}

func TestBuildGenAIAttributesDropsSensitiveKeys(t *testing.T) {
	out := EnsureNoSensitiveKeys(map[string]any{
		AttrGenAISystem:               "openai",
		"Authorization":               "Bearer secret",
		"api_key":                     "sk-123",
		"Cookie":                      "session=abc",
		"gen_ai.request.api_key_hint": "x",
	})
	for _, k := range []string{"Authorization", "api_key", "Cookie", "gen_ai.request.api_key_hint"} {
		if _, ok := out[k]; ok {
			t.Fatalf("sensitive key %q must be stripped: %+v", k, out)
		}
	}
	if out[AttrGenAISystem] != "openai" {
		t.Fatalf("non-sensitive attribute dropped: %+v", out)
	}

	// BuildGenAIAttributes output must never contain sensitive keys.
	for _, e := range []GenAIEvent{
		{Provider: "openai", RequestModel: "m"},
		{Provider: "Authorization: Bearer x"},
	} {
		for k := range BuildGenAIAttributes(e) {
			if IsSensitiveKey(k) {
				t.Fatalf("BuildGenAIAttributes produced sensitive key %q", k)
			}
		}
	}
}

func TestBuildGenAIAttributesTruncatesLongValues(t *testing.T) {
	long := strings.Repeat("a", MaxAttributeValueLen+256)
	got := BuildGenAIAttributes(GenAIEvent{Provider: "openai", RequestModel: long})
	v, ok := got[AttrGenAIRequestModel].(string)
	if !ok {
		t.Fatalf("expected string attribute, got %T", got[AttrGenAIRequestModel])
	}
	if len(v) != MaxAttributeValueLen {
		t.Fatalf("expected truncated length %d, got %d", MaxAttributeValueLen, len(v))
	}
	if !strings.HasPrefix(long, v) {
		t.Fatal("truncated value is not a prefix of the input")
	}
}

func TestSanitizeAttributeValue(t *testing.T) {
	if got := SanitizeAttributeValue(42); got != 42 {
		t.Fatalf("non-string value should pass through, got %v", got)
	}
	short := "ok"
	if got := SanitizeAttributeValue(short); got != short {
		t.Fatalf("short string should pass through, got %v", got)
	}
}

func TestIsSensitiveKey(t *testing.T) {
	for _, k := range []string{"Authorization", "api_key", "x-api-key", "Cookie", "set-cookie", "password", "client_secret"} {
		if !IsSensitiveKey(k) {
			t.Fatalf("expected %q to be sensitive", k)
		}
	}
	for _, k := range []string{AttrGenAISystem, AttrGenAIUsageInputTokens, AttrGenAIRequestModel, "http.status_code"} {
		if IsSensitiveKey(k) {
			t.Fatalf("expected %q to be safe", k)
		}
	}
}

func TestGenAIEventFromUsageSuccess(t *testing.T) {
	e := GenAIEventFromUsage(GenAIRequestResult{
		Provider:         "openai",
		RequestModel:     "gpt-4o-mini",
		ResponseModel:    "gpt-4o-mini-2024-07-18",
		InputTokens:      100,
		OutputTokens:     30,
		LatencyMs:        2000,
		TTFTMs:           500,
		FirstTextMs:      520,
		FirstReasoningMs: 300,
		Retries:          2,
		StatusCode:       200,
	})
	if e.ErrorType != "" {
		t.Fatalf("success status must not yield an error type, got %q", e.ErrorType)
	}
	// 30 tokens over the 1500ms generation window after TTFT.
	if e.TPS != 20 {
		t.Fatalf("expected TPS 20, got %v", e.TPS)
	}
	attrs := BuildGenAIAttributes(e)
	if _, ok := attrs[AttrGenAIErrorType]; ok {
		t.Fatalf("success event must not emit %s", AttrGenAIErrorType)
	}
	for k, want := range map[string]any{
		AttrGenAISystem:            "openai",
		AttrGenAIRequestModel:      "gpt-4o-mini",
		AttrGenAIResponseModel:     "gpt-4o-mini-2024-07-18",
		AttrGenAIUsageInputTokens:  int64(100),
		AttrGenAIUsageOutputTokens: int64(30),
		AttrGenAITTFTMs:            int64(500),
		AttrGenAIFirstTextMs:       int64(520),
		AttrGenAIFirstReasoningMs:  int64(300),
		AttrGenAITokensPerSecond:   float64(20),
		AttrGenAIRetryCount:        2,
	} {
		if attrs[k] != want {
			t.Fatalf("attribute %s: want %v, got %v", k, want, attrs[k])
		}
	}
	for k := range attrs {
		if IsSensitiveKey(k) {
			t.Fatalf("BuildGenAIAttributes produced sensitive key %q", k)
		}
	}
}

func TestGenAIEventFromUsageErrorStatus(t *testing.T) {
	cases := map[int]string{
		400: "invalid_request",
		401: "authentication_error",
		403: "authentication_error",
		404: "not_found",
		408: "timeout",
		429: "rate_limit",
		500: "upstream_error",
		503: "upstream_error",
		418: "http_error",
	}
	for status, want := range cases {
		e := GenAIEventFromUsage(GenAIRequestResult{RequestModel: "m", StatusCode: status})
		if e.ErrorType != want {
			t.Fatalf("status %d: want error type %q, got %q", status, want, e.ErrorType)
		}
		attrs := BuildGenAIAttributes(e)
		if attrs[AttrGenAIErrorType] != want {
			t.Fatalf("status %d: want attribute %q, got %v", status, want, attrs[AttrGenAIErrorType])
		}
		for k := range attrs {
			if IsSensitiveKey(k) {
				t.Fatalf("status %d produced sensitive key %q", status, k)
			}
		}
	}

	// A caller-supplied error type is preserved.
	if e := GenAIEventFromUsage(GenAIRequestResult{StatusCode: 502, ErrorType: "upstream_timeout"}); e.ErrorType != "upstream_timeout" {
		t.Fatalf("explicit error type must be preserved, got %q", e.ErrorType)
	}
	// Non-error status stays empty.
	if e := GenAIEventFromUsage(GenAIRequestResult{StatusCode: 204}); e.ErrorType != "" {
		t.Fatalf("non-error status must not yield an error type, got %q", e.ErrorType)
	}
}
