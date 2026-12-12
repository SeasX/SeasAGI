package ctxcompact

import (
	"strings"
	"testing"
)

func msg(role, content string) map[string]any {
	return map[string]any{"role": role, "content": content}
}

func bigText(n int) string { return strings.Repeat("x", n) }

func TestCompactDisabledOrUnderBudget(t *testing.T) {
	messages := []map[string]any{msg("system", "be nice"), msg("user", bigText(4000))}

	disabled := Compact(append([]map[string]any(nil), messages...), Options{Enabled: false})
	if disabled.Compacted || disabled.Summarized != 0 {
		t.Fatalf("disabled compaction must be a no-op: %+v", disabled)
	}

	fits := Compact(append([]map[string]any(nil), messages...), Options{Enabled: true, MaxTokens: 100000})
	if fits.Compacted {
		t.Fatal("prompt under budget must not be compacted")
	}
	if fits.OriginalTokens != fits.CompactedTokens {
		t.Fatalf("token counts differ without compaction: %d vs %d", fits.OriginalTokens, fits.CompactedTokens)
	}
}

func TestCompactKeepsSystemAndNewestUserTurn(t *testing.T) {
	messages := []map[string]any{
		msg("system", "you are a coding agent"),
		msg("user", "old question "+bigText(8000)),
		msg("assistant", "old answer "+bigText(8000)),
		msg("user", "NEWEST REQUEST must survive"),
	}
	res := Compact(messages, Options{Enabled: true, MaxTokens: 1000, KeepImages: true})
	if !res.Compacted {
		t.Fatal("expected compaction")
	}
	if messages[0]["content"] != "you are a coding agent" {
		t.Fatalf("system prompt changed: %v", messages[0]["content"])
	}
	if got := messages[3]["content"]; got != "NEWEST REQUEST must survive" {
		t.Fatalf("newest user turn changed: %v", got)
	}
	if !strings.Contains(messages[1]["content"].(string), "compacted earlier user message") {
		t.Fatalf("old user message not compacted: %v", messages[1]["content"])
	}
	if !strings.Contains(messages[2]["content"].(string), "compacted earlier assistant message") {
		t.Fatalf("old assistant message not compacted: %v", messages[2]["content"])
	}
	if res.CompactedTokens >= res.OriginalTokens {
		t.Fatalf("compaction did not reduce tokens: %d -> %d", res.OriginalTokens, res.CompactedTokens)
	}
	if res.SavedPercent <= 0 || res.SavedPercent > 100 {
		t.Fatalf("saved percent out of range: %d", res.SavedPercent)
	}
	if res.Trigger != "size" {
		t.Fatalf("trigger = %q, want size", res.Trigger)
	}
}

func TestCompactCacheExpiredTriggersEarlier(t *testing.T) {
	messages := []map[string]any{
		msg("user", bigText(20000)),
		msg("assistant", bigText(20000)),
		msg("user", "current"),
	}
	// 10000 tokens of history sits below the hard limit but above the cache-expiry limit.
	sizeOnly := Compact(copyMessages(messages), Options{Enabled: true, MaxTokens: 200000})
	if sizeOnly.Compacted {
		t.Fatal("should not compact under the hard size limit")
	}
	cache := Compact(copyMessages(messages), Options{
		Enabled:        true,
		MaxTokens:      200000,
		CacheExpired:   true,
		CacheMaxTokens: 100,
	})
	if !cache.Compacted || cache.Trigger != "cache" {
		t.Fatalf("cache trigger did not fire: %+v", cache)
	}
}

func TestCompactKeepsImagesAndToolCallPairing(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": bigText(9000)},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAA"}},
		}},
		{"role": "assistant", "content": bigText(5000), "tool_calls": []any{
			map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "read", "arguments": "{}"}},
		}},
		{"role": "tool", "tool_call_id": "call_1", "content": bigText(9000)},
		msg("user", "answer now"),
	}
	res := Compact(messages, Options{Enabled: true, MaxTokens: 100, KeepImages: true})
	if !res.Compacted {
		t.Fatal("expected compaction")
	}
	blocks, ok := messages[0]["content"].([]any)
	if !ok {
		t.Fatalf("user content type = %T, want []any", messages[0]["content"])
	}
	var sawImage bool
	for _, raw := range blocks {
		if block, ok := raw.(map[string]any); ok && block["type"] == "image_url" {
			sawImage = true
		}
	}
	if !sawImage {
		t.Fatal("image block must be preserved when KeepImages=true")
	}
	if _, ok := messages[1]["tool_calls"]; !ok {
		t.Fatal("assistant tool_calls must survive compaction (tool pairing)")
	}
	if !strings.Contains(messages[2]["content"].(string), "tool output") {
		t.Fatalf("tool output not compacted: %v", messages[2]["content"])
	}
}

func TestCompactRespectsRoleBudgets(t *testing.T) {
	// Two older user turns (~10k tokens each) plus the protected tail; the user budget only fits the newer one.
	messages := []map[string]any{
		msg("user", bigText(40000)),
		msg("user", bigText(40000)),
		msg("user", "final"),
	}
	res := Compact(messages, Options{Enabled: true, MaxTokens: 15000, UserBudget: 11000})
	if res.Summarized != 1 {
		t.Fatalf("summarized = %d, want 1 (newest older user turn kept under budget)", res.Summarized)
	}
	if !strings.Contains(messages[0]["content"].(string), "compacted") {
		t.Fatalf("oldest user message should be compacted: %v", messages[0]["content"])
	}
	if strings.Contains(messages[1]["content"].(string), "compacted") {
		t.Fatalf("newest older user message should be kept: %v", messages[1]["content"])
	}
}

func TestEstimateTextTokens(t *testing.T) {
	if got := estimateTextTokens(""); got != 0 {
		t.Fatalf("empty = %d, want 0", got)
	}
	if got := estimateTextTokens("abcdefgh"); got != 2 {
		t.Fatalf("ascii = %d, want 2", got)
	}
	if got := estimateTextTokens("你好世界"); got != 4 {
		t.Fatalf("cjk = %d, want 4", got)
	}
}

func copyMessages(in []map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, m := range in {
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[i] = cp
	}
	return out
}
