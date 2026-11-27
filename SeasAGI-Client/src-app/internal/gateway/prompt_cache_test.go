package gateway

import (
	"testing"
	"time"
)

// MAG-8: known TTL-capable providers pass the prompt-cache TTL through.
func TestPromptCacheTTLForKnownProvider(t *testing.T) {
	for _, provider := range []string{"anthropic", "Anthropic", " claude ", "bedrock-anthropic"} {
		got, ok := promptCacheTTLFor(provider, time.Hour)
		if !ok {
			t.Fatalf("%q: expected TTL passthrough to be allowed", provider)
		}
		if got != time.Hour {
			t.Fatalf("%q: ttl = %v, want 1h", provider, got)
		}
	}
}

// MAG-8: unknown providers must not receive a TTL hint.
func TestPromptCacheTTLForUnknownProvider(t *testing.T) {
	for _, provider := range []string{"openai", "deepseek", "gemini", "unknown", ""} {
		if got, ok := promptCacheTTLFor(provider, time.Hour); ok || got != 0 {
			t.Fatalf("%q: TTL must not pass through, got (%v, %v)", provider, got, ok)
		}
	}
	if _, ok := promptCacheTTLFor("anthropic", 0); ok {
		t.Fatal("non-positive TTL must not be passed through")
	}
}

func cacheControlBody() map[string]any {
	return map[string]any{
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{
						"type":          "text",
						"text":          "hello",
						"cache_control": map[string]any{"type": "ephemeral", "ttl": "1h"},
					},
				},
			},
		},
	}
}

func cacheControlTTL(t *testing.T, body map[string]any) any {
	t.Helper()
	msg := body["messages"].([]any)[0].(map[string]any)
	block := msg["content"].([]any)[0].(map[string]any)
	cc := block["cache_control"].(map[string]any)
	return cc["ttl"]
}

// MAG-8: an unknown provider's request body has its TTL hint stripped.
func TestSanitizePromptCacheTTLStripsUnknownProvider(t *testing.T) {
	body := cacheControlBody()
	if !sanitizePromptCacheTTL(body, "deepseek") {
		t.Fatal("expected body to be modified for unknown provider")
	}
	if ttl := cacheControlTTL(t, body); ttl != nil {
		t.Fatalf("ttl should be removed, got %v", ttl)
	}
}

// MAG-8: a known TTL-capable provider keeps the TTL hint.
func TestSanitizePromptCacheTTLKeepsKnownProvider(t *testing.T) {
	body := cacheControlBody()
	if sanitizePromptCacheTTL(body, "anthropic") {
		t.Fatal("known provider body must not be modified")
	}
	if ttl := cacheControlTTL(t, body); ttl != "1h" {
		t.Fatalf("ttl = %v, want 1h", ttl)
	}
}
