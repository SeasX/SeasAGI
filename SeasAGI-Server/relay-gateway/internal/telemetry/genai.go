// MAG-6: OpenTelemetry gen_ai semantic conventions.
//
// This file defines a small, dependency-free slice of the gen_ai attributes so
// request spans can be exported with a stable, normalized vocabulary. Attribute
// names follow the OpenTelemetry GenAI semantic conventions closely enough to be
// consumed by standard collectors.
package telemetry

import "strings"

// gen_ai attribute names (approximating the OpenTelemetry GenAI conventions).
const (
	AttrGenAISystem            = "gen_ai.system"
	AttrGenAIRequestModel      = "gen_ai.request.model"
	AttrGenAIResponseModel     = "gen_ai.response.model"
	AttrGenAIUsageInputTokens  = "gen_ai.usage.input_tokens"
	AttrGenAIUsageOutputTokens = "gen_ai.usage.output_tokens"
	AttrGenAITTFTMs            = "gen_ai.response.time_to_first_token_ms"
	AttrGenAIFirstTextMs       = "gen_ai.response.first_text_ms"
	AttrGenAIFirstReasoningMs  = "gen_ai.response.first_reasoning_ms"
	AttrGenAITokensPerSecond   = "gen_ai.response.tokens_per_second"
	AttrGenAIRetryCount        = "gen_ai.request.retry_count"
	AttrGenAIErrorType         = "gen_ai.error.type"
)

// MaxAttributeValueLen is the maximum byte length kept for a string attribute value.
const MaxAttributeValueLen = 1024

// GenAIEvent is the minimal normalized input for building gen_ai span attributes.
type GenAIEvent struct {
	Provider         string
	RequestModel     string
	ResponseModel    string
	InputTokens      int64
	OutputTokens     int64
	TTFTMs           int64
	FirstTextMs      int64
	FirstReasoningMs int64
	TPS              float64
	Retries          int
	ErrorType        string
}

// IsSensitiveKey reports whether an attribute key must never be exported.
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	switch k {
	case "authorization", "proxy-authorization", "api_key", "apikey", "x-api-key",
		"cookie", "set-cookie", "password", "secret", "access_token", "refresh_token":
		return true
	}
	for _, frag := range []string{"authorization", "api_key", "apikey", "cookie", "password", "secret"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	return false
}

// SanitizeAttributeValue truncates over-long string values; other types pass through.
func SanitizeAttributeValue(v any) any {
	if s, ok := v.(string); ok && len(s) > MaxAttributeValueLen {
		return s[:MaxAttributeValueLen]
	}
	return v
}

// EnsureNoSensitiveKeys drops sensitive keys and truncates over-long values.
func EnsureNoSensitiveKeys(attrs map[string]any) map[string]any {
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		if IsSensitiveKey(k) {
			continue
		}
		out[k] = SanitizeAttributeValue(v)
	}
	return out
}

// GenAIRequestResult is the normalized outcome of one completed upstream request.
type GenAIRequestResult struct {
	Provider         string
	RequestModel     string
	ResponseModel    string
	InputTokens      int64
	OutputTokens     int64
	LatencyMs        int64
	TTFTMs           int64
	FirstTextMs      int64
	FirstReasoningMs int64
	TPS              float64
	Retries          int
	StatusCode       int
	ErrorType        string
}

// ErrorTypeForStatus maps an HTTP status code to a normalized gen_ai.error.type.
// It returns an empty string for non-error statuses.
func ErrorTypeForStatus(statusCode int) string {
	switch {
	case statusCode < 400:
		return ""
	case statusCode == 400:
		return "invalid_request"
	case statusCode == 401 || statusCode == 403:
		return "authentication_error"
	case statusCode == 404:
		return "not_found"
	case statusCode == 408:
		return "timeout"
	case statusCode == 429:
		return "rate_limit"
	case statusCode >= 500:
		return "upstream_error"
	default:
		return "http_error"
	}
}

// GenAIEventFromUsage builds a GenAIEvent from a completed request result.
// A statusCode >= 400 always yields an ErrorType, and TPS is derived from the
// output tokens over the generation window when not supplied.
func GenAIEventFromUsage(r GenAIRequestResult) GenAIEvent {
	e := GenAIEvent{
		Provider:         r.Provider,
		RequestModel:     r.RequestModel,
		ResponseModel:    r.ResponseModel,
		InputTokens:      r.InputTokens,
		OutputTokens:     r.OutputTokens,
		TTFTMs:           r.TTFTMs,
		FirstTextMs:      r.FirstTextMs,
		FirstReasoningMs: r.FirstReasoningMs,
		Retries:          r.Retries,
		ErrorType:        r.ErrorType,
	}
	if r.StatusCode >= 400 && e.ErrorType == "" {
		e.ErrorType = ErrorTypeForStatus(r.StatusCode)
	}
	if r.TPS > 0 {
		e.TPS = r.TPS
	} else if e.OutputTokens > 0 {
		genMs := r.LatencyMs
		if r.TTFTMs > 0 && r.TTFTMs < genMs {
			genMs -= r.TTFTMs
		}
		if genMs > 0 {
			e.TPS = float64(e.OutputTokens) * 1000 / float64(genMs)
		}
	}
	return e
}

// BuildGenAIAttributes maps a GenAIEvent to gen_ai span attributes, emitting only
// attributes that carry a meaningful value and stripping sensitive keys.
func BuildGenAIAttributes(e GenAIEvent) map[string]any {
	attrs := make(map[string]any, 11)
	if e.Provider != "" {
		attrs[AttrGenAISystem] = e.Provider
	}
	if e.RequestModel != "" {
		attrs[AttrGenAIRequestModel] = e.RequestModel
	}
	if e.ResponseModel != "" {
		attrs[AttrGenAIResponseModel] = e.ResponseModel
	}
	if e.InputTokens > 0 {
		attrs[AttrGenAIUsageInputTokens] = e.InputTokens
	}
	if e.OutputTokens > 0 {
		attrs[AttrGenAIUsageOutputTokens] = e.OutputTokens
	}
	if e.TTFTMs > 0 {
		attrs[AttrGenAITTFTMs] = e.TTFTMs
	}
	if e.FirstTextMs > 0 {
		attrs[AttrGenAIFirstTextMs] = e.FirstTextMs
	}
	if e.FirstReasoningMs > 0 {
		attrs[AttrGenAIFirstReasoningMs] = e.FirstReasoningMs
	}
	if e.TPS > 0 {
		attrs[AttrGenAITokensPerSecond] = e.TPS
	}
	if e.Retries > 0 {
		attrs[AttrGenAIRetryCount] = e.Retries
	}
	if e.ErrorType != "" {
		attrs[AttrGenAIErrorType] = e.ErrorType
	}
	return EnsureNoSensitiveKeys(attrs)
}
