package usage

import "strings"

// UsageRaw is the raw vendor-reported usage before normalization. Cache writes
// may optionally be split by TTL; when not split, CacheWriteTokens is used and
// priced at the 5-minute rate.
type UsageRaw struct {
	InputTokens  int64
	OutputTokens int64

	CacheReadTokens    int64
	CacheWriteTokens   int64
	CacheWrite5mTokens int64
	CacheWrite1hTokens int64

	ReasoningTokens int64
	ServiceTier     string
}

// cacheInclusiveProviders have input tokens that already include cache hits
// (cached tokens are a subset of prompt_tokens). Anthropic semantics are the
// opposite: input_tokens excludes cache reads/writes.
var cacheInclusiveProviders = map[string]bool{
	"openai": true, "azure": true, "azure-openai": true, "gemini": true,
	"google": true, "vertex": true, "vertexai": true, "deepseek": true,
	"qwen": true, "dashscope": true, "moonshot": true, "kimi": true,
	"zhipu": true, "glm": true, "minimax": true, "xai": true, "groq": true,
	"mistral": true, "openrouter": true, "ollama": true, "ollama-cloud": true,
}

// NormalizeUsage normalizes vendor-specific raw usage into v2 details, ensuring
//
//	InputTokens == Uncached + CacheRead + CacheWrite
//	OutputTokens == NonReasoning + Reasoning
//
// For inputs whose cache writes are already split by TTL, it also backfills the
// CacheWriteTokens total.
func NormalizeUsage(provider string, raw UsageRaw) UsageDetail {
	d := UsageDetail{
		InputTokens:         raw.InputTokens,
		OutputTokens:        raw.OutputTokens,
		CacheReadTokens:     raw.CacheReadTokens,
		CacheWriteTokens:    raw.CacheWriteTokens,
		CacheWrite5mTokens:  raw.CacheWrite5mTokens,
		CacheWrite1hTokens:  raw.CacheWrite1hTokens,
		ReasoningTokens:     raw.ReasoningTokens,
		ServiceTier:         raw.ServiceTier,
		UncachedInputTokens: 0,
	}

	if d.CacheWrite5mTokens > 0 || d.CacheWrite1hTokens > 0 {
		d.CacheWriteTokens = d.CacheWrite5mTokens + d.CacheWrite1hTokens
	}

	cacheTotal := d.CacheReadTokens + d.CacheWriteTokens
	if isCacheInclusiveProvider(provider) {
		// OpenAI semantics: prompt_tokens includes cache hits; subtract to get the
		// true uncached input.
		uncached := d.InputTokens - cacheTotal
		if uncached < 0 {
			// When upstream returns only partial details, do not correct to negative;
			// leave the discrepancy to the token quality check.
			uncached = 0
		}
		d.UncachedInputTokens = uncached
	} else {
		// Anthropic semantics: input_tokens excludes cache, so the total must add it.
		d.UncachedInputTokens = d.InputTokens
		d.InputTokens += cacheTotal
	}

	if d.OutputTokens > d.ReasoningTokens {
		d.NonReasoningOutput = d.OutputTokens - d.ReasoningTokens
	}
	return d
}

// isCacheInclusiveProvider reports whether a provider uses "cache included in
// input" semantics. Unknown providers are treated as inclusive, matching the
// legacy gateway behavior.
func isCacheInclusiveProvider(provider string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return true
	}
	if strings.Contains(p, "anthropic") || strings.Contains(p, "claude") {
		return false
	}
	if v, ok := cacheInclusiveProviders[p]; ok {
		return v
	}
	return true
}

// ParseCacheWriteTTL extracts the 5-minute and 1-hour TTL cache write tokens
// from an Anthropic-style cache_creation detail; when fields are missing it
// returns 0 and the caller falls back to the total.
func ParseCacheWriteTTL(usage map[string]any) (ttl5m, ttl1h int64) {
	if usage == nil {
		return 0, 0
	}
	detail, ok := usage["cache_creation"].(map[string]any)
	if !ok {
		return 0, 0
	}
	if v, ok := detail["ephemeral_5m_input_tokens"].(float64); ok {
		ttl5m = int64(v)
	}
	if v, ok := detail["ephemeral_1h_input_tokens"].(float64); ok {
		ttl1h = int64(v)
	}
	return ttl5m, ttl1h
}

// classifyTokenQuality determines the quality of token accounting for a request.
// Returns one of: "complete", "inconsistent", "unclassified".
//
// - "complete": all v2 breakdown fields are populated and invariants hold.
// - "inconsistent": v2 breakdown fields are partially populated or invariants fail.
// - "unclassified": no v2 breakdown provided (legacy mode).
func classifyTokenQuality(d UsageDetail) string {
	hasV2 := d.CacheReadTokens > 0 || d.CacheWriteTokens > 0 ||
		d.UncachedInputTokens > 0 || d.ReasoningTokens > 0 ||
		d.NonReasoningOutput > 0 || d.UnclassifiedTokens > 0

	if !hasV2 {
		return "unclassified"
	}

	// Check invariants:
	//   inputTotal = uncached + cacheRead + cacheWrite
	//   outputTotal = nonReasoning + reasoning
	//   grandTotal = inputTotal + outputTotal + unclassified
	inputTotal := d.UncachedInputTokens + d.CacheReadTokens + d.CacheWriteTokens
	outputTotal := d.NonReasoningOutput + d.ReasoningTokens
	grandTotal := inputTotal + outputTotal + d.UnclassifiedTokens

	// If all breakdown fields are zero but we have tokens, it's unclassified
	if inputTotal == 0 && outputTotal == 0 && d.UnclassifiedTokens == 0 {
		return "unclassified"
	}

	// Check consistency: input/output totals should match the raw values
	consistent := true
	if inputTotal > 0 && inputTotal != d.InputTokens && d.InputTokens > 0 {
		// Some providers use subset semantics (cache included in input)
		// vs independent semantics (cache separate from input)
		// Either way, if the difference is large, flag as inconsistent
		diff := inputTotal - d.InputTokens
		if diff < 0 {
			diff = -diff
		}
		if diff > d.InputTokens/10 { // >10% discrepancy
			consistent = false
		}
	}
	if outputTotal > 0 && outputTotal != d.OutputTokens && d.OutputTokens > 0 {
		diff := outputTotal - d.OutputTokens
		if diff < 0 {
			diff = -diff
		}
		if diff > d.OutputTokens/10 {
			consistent = false
		}
	}
	_ = grandTotal

	if !consistent {
		return "inconsistent"
	}
	return "complete"
}

// ParseTokenBreakdown extracts v2 token breakdown from an OpenAI-style usage object.
// Handles both subset semantics (Anthropic: cache tokens included in input total)
// and independent semantics (OpenAI: cache tokens separate).
func ParseTokenBreakdown(usage map[string]any) (cacheRead, cacheWrite, reasoning, unclassified int64) {
	if usage == nil {
		return 0, 0, 0, 0
	}

	// OpenAI: prompt_tokens_details.cached_tokens
	if ptd, ok := usage["prompt_tokens_details"].(map[string]any); ok {
		if ct, ok := ptd["cached_tokens"].(float64); ok {
			cacheRead = int64(ct)
		}
	}

	// Anthropic: cache_creation_input_tokens + cache_read_input_tokens
	if ccit, ok := usage["cache_creation_input_tokens"].(float64); ok {
		cacheWrite = int64(ccit)
	}
	if crit, ok := usage["cache_read_input_tokens"].(float64); ok {
		cacheRead = int64(crit)
	}

	// OpenAI: completion_tokens_details.reasoning_tokens
	if ctd, ok := usage["completion_tokens_details"].(map[string]any); ok {
		if rt, ok := ctd["reasoning_tokens"].(float64); ok {
			reasoning = int64(rt)
		}
	}

	// Anthropic: usage is nested in response, not in the same structure
	// Anthropic reasoning is output_tokens minus non-reasoning
	// This is handled by the caller if needed

	return cacheRead, cacheWrite, reasoning, unclassified
}

// ExtractRateLimitHeaders extracts rate-limit info from HTTP response headers.
// Returns (remaining, limit, resetTimestamp).
func ExtractRateLimitHeaders(headers map[string][]string) (remaining, limit int, reset int64) {
	for k, vs := range headers {
		lk := toLower(k)
		if len(vs) == 0 {
			continue
		}
		v := vs[0]
		switch lk {
		case "x-ratelimit-remaining", "ratelimit-remaining":
			remaining = parseIntSafe(v)
		case "x-ratelimit-limit", "ratelimit-limit":
			limit = parseIntSafe(v)
		case "x-ratelimit-reset", "ratelimit-reset":
			reset = parseIntSafe64(v)
		}
	}
	return
}

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := range s {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		b[i] = c
	}
	return string(b)
}

func parseIntSafe(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func parseIntSafe64(s string) int64 {
	n := int64(0)
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int64(c-'0')
	}
	return n
}
