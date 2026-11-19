package usage

import (
	"testing"
)

func TestClassifyTokenQuality(t *testing.T) {
	cases := []struct {
		name string
		d    UsageDetail
		want string
	}{
		{
			name: "no v2 breakdown is unclassified",
			d:    UsageDetail{InputTokens: 50, OutputTokens: 10},
			want: "unclassified",
		},
		{
			name: "all zero is unclassified",
			d:    UsageDetail{},
			want: "unclassified",
		},
		{
			name: "consistent breakdown is complete",
			d: UsageDetail{
				InputTokens: 100, OutputTokens: 20,
				UncachedInputTokens: 60, CacheReadTokens: 40,
				ReasoningTokens: 5, NonReasoningOutput: 15,
			},
			want: "complete",
		},
		{
			name: "input discrepancy over 10 percent is inconsistent",
			d: UsageDetail{
				InputTokens: 100, UncachedInputTokens: 10,
			},
			want: "inconsistent",
		},
		{
			name: "output discrepancy over 10 percent is inconsistent",
			d: UsageDetail{
				OutputTokens: 100, NonReasoningOutput: 10,
			},
			want: "inconsistent",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyTokenQuality(tc.d); got != tc.want {
				t.Fatalf("classifyTokenQuality = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseTokenBreakdownOpenAI(t *testing.T) {
	usage := map[string]any{
		"prompt_tokens":     float64(100),
		"completion_tokens": float64(20),
		"prompt_tokens_details": map[string]any{
			"cached_tokens": float64(40),
		},
		"completion_tokens_details": map[string]any{
			"reasoning_tokens": float64(5),
		},
	}
	cacheRead, cacheWrite, reasoning, unclassified := ParseTokenBreakdown(usage)
	if cacheRead != 40 || cacheWrite != 0 || reasoning != 5 || unclassified != 0 {
		t.Fatalf("got (read=%d write=%d reasoning=%d unclassified=%d), want (40,0,5,0)",
			cacheRead, cacheWrite, reasoning, unclassified)
	}
}

func TestParseTokenBreakdownAnthropic(t *testing.T) {
	usage := map[string]any{
		"cache_creation_input_tokens": float64(12),
		"cache_read_input_tokens":     float64(30),
	}
	cacheRead, cacheWrite, reasoning, unclassified := ParseTokenBreakdown(usage)
	if cacheRead != 30 || cacheWrite != 12 || reasoning != 0 || unclassified != 0 {
		t.Fatalf("got (read=%d write=%d reasoning=%d unclassified=%d), want (30,12,0,0)",
			cacheRead, cacheWrite, reasoning, unclassified)
	}
}

func TestParseTokenBreakdownNil(t *testing.T) {
	r, w, reason, u := ParseTokenBreakdown(nil)
	if r != 0 || w != 0 || reason != 0 || u != 0 {
		t.Fatalf("nil usage should yield all zeros, got (%d,%d,%d,%d)", r, w, reason, u)
	}
}

// OpenAI semantics: prompt_tokens includes cache hits, so uncached input = input - cacheRead - cacheWrite.
func TestNormalizeUsageOpenAIInclusive(t *testing.T) {
	d := NormalizeUsage("openai", UsageRaw{
		InputTokens:     100,
		OutputTokens:    20,
		CacheReadTokens: 40,
		ReasoningTokens: 5,
	})
	if d.InputTokens != 100 || d.UncachedInputTokens != 60 || d.CacheReadTokens != 40 {
		t.Fatalf("unexpected input split: %+v", d)
	}
	if d.NonReasoningOutput != 15 || d.ReasoningTokens != 5 {
		t.Fatalf("unexpected output split: %+v", d)
	}
}

// Anthropic semantics: input_tokens excludes cache, so the total must add cache reads/writes.
func TestNormalizeUsageAnthropicIndependent(t *testing.T) {
	d := NormalizeUsage("anthropic", UsageRaw{
		InputTokens:      100,
		OutputTokens:     20,
		CacheReadTokens:  40,
		CacheWriteTokens: 10,
	})
	if d.UncachedInputTokens != 100 {
		t.Fatalf("expected uncached 100, got %d", d.UncachedInputTokens)
	}
	if d.InputTokens != 150 {
		t.Fatalf("expected total input 150, got %d", d.InputTokens)
	}
}

// TTL split takes precedence over the total, and backfills CacheWriteTokens.
func TestNormalizeUsageCacheWriteTTL(t *testing.T) {
	d := NormalizeUsage("anthropic", UsageRaw{
		InputTokens:        100,
		CacheWrite5mTokens: 6,
		CacheWrite1hTokens: 4,
	})
	if d.CacheWriteTokens != 10 || d.CacheWrite5mTokens != 6 || d.CacheWrite1hTokens != 4 {
		t.Fatalf("unexpected cache write split: %+v", d)
	}
	if d.InputTokens != 110 || d.UncachedInputTokens != 100 {
		t.Fatalf("unexpected input total: %+v", d)
	}
}

// When upstream returns only partial details, the uncached input must not go negative.
func TestNormalizeUsageClampsNegativeUncached(t *testing.T) {
	d := NormalizeUsage("openai", UsageRaw{
		InputTokens:     10,
		CacheReadTokens: 50,
	})
	if d.UncachedInputTokens != 0 {
		t.Fatalf("expected uncached 0, got %d", d.UncachedInputTokens)
	}
}

// Unknown providers match the legacy gateway behavior: treated with cache-inclusive semantics.
func TestNormalizeUsageUnknownProviderIsInclusive(t *testing.T) {
	d := NormalizeUsage("", UsageRaw{InputTokens: 100, CacheReadTokens: 40})
	if d.UncachedInputTokens != 60 {
		t.Fatalf("expected inclusive semantics, got uncached=%d", d.UncachedInputTokens)
	}
}

func TestParseCacheWriteTTL(t *testing.T) {
	ttl5m, ttl1h := ParseCacheWriteTTL(map[string]any{
		"cache_creation": map[string]any{
			"ephemeral_5m_input_tokens": float64(7),
			"ephemeral_1h_input_tokens": float64(3),
		},
	})
	if ttl5m != 7 || ttl1h != 3 {
		t.Fatalf("got (5m=%d 1h=%d), want (7,3)", ttl5m, ttl1h)
	}
	if a, b := ParseCacheWriteTTL(nil); a != 0 || b != 0 {
		t.Fatalf("nil usage should yield zeros, got (%d,%d)", a, b)
	}
}

func TestExtractRateLimitHeaders(t *testing.T) {
	headers := map[string][]string{
		"X-RateLimit-Remaining": {"42"},
		"x-ratelimit-limit":     {"100"},
		"X-RateLimit-Reset":     {"1700000000"},
	}
	remaining, limit, reset := ExtractRateLimitHeaders(headers)
	if remaining != 42 || limit != 100 || reset != 1700000000 {
		t.Fatalf("got (remaining=%d limit=%d reset=%d), want (42,100,1700000000)", remaining, limit, reset)
	}
}

func TestExtractRateLimitHeadersVariants(t *testing.T) {
	headers := map[string][]string{
		"ratelimit-remaining": {"7"},
		"ratelimit-limit":     {"9"},
		"ratelimit-reset":     {"123"},
	}
	remaining, limit, reset := ExtractRateLimitHeaders(headers)
	if remaining != 7 || limit != 9 || reset != 123 {
		t.Fatalf("got (remaining=%d limit=%d reset=%d), want (7,9,123)", remaining, limit, reset)
	}
}

func TestExtractRateLimitHeadersEdgeCases(t *testing.T) {
	// Empty value slices should be skipped
	if r, l, reset := ExtractRateLimitHeaders(map[string][]string{"x-ratelimit-remaining": {}}); r != 0 || l != 0 || reset != 0 {
		t.Fatalf("empty value should be skipped, got (%d,%d,%d)", r, l, reset)
	}
	// A non-numeric string is truncated at the first non-digit it hits → 0
	if r, _, _ := ExtractRateLimitHeaders(map[string][]string{"x-ratelimit-remaining": {"abc"}}); r != 0 {
		t.Fatalf("non-numeric should parse to 0, got %d", r)
	}
	// Parse leading digits
	if r, _, _ := ExtractRateLimitHeaders(map[string][]string{"x-ratelimit-remaining": {"12abc"}}); r != 12 {
		t.Fatalf("prefix digits should parse, got %d", r)
	}
}
