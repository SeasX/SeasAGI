package gateway

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

func newCacheTestService(t *testing.T, enabled bool) *Service {
	t.Helper()
	cfg := config.NewServiceWithPath(config.AppConfig{
		ResponseCache: &config.ResponseCacheConfig{Enabled: enabled, TTLSeconds: 60, MaxEntries: 10},
	}, filepath.Join(t.TempDir(), "config.json"))
	return &Service{configSvc: cfg}
}

func TestCacheKeyEligibility(t *testing.T) {
	s := newCacheTestService(t, true)
	base := protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []map[string]any{{"role": "user", "content": "hello"}},
		Extra:    map[string]any{},
	}

	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	if _, ok := s.cacheKeyFor(req, &base, map[string]any{"messages": []any{}}, "gpt-4o", false); !ok {
		t.Fatal("plain text non-stream chat should be cacheable")
	}

	stream := base
	stream.Stream = true
	if _, ok := s.cacheKeyFor(req, &stream, nil, "gpt-4o", false); ok {
		t.Fatal("streaming request must never be cacheable")
	}

	if _, ok := s.cacheKeyFor(req, &base, nil, "gpt-4o", true); ok {
		t.Fatal("sensitive request must not be cacheable")
	}

	withTools := map[string]any{"tools": []any{map[string]any{"type": "function"}}}
	if _, ok := s.cacheKeyFor(req, &base, withTools, "gpt-4o", false); ok {
		t.Fatal("tools request must not be cacheable")
	}

	multimodal := base
	multimodal.Messages = []map[string]any{{"role": "user", "content": []any{
		map[string]any{"type": "image_url"},
	}}}
	if _, ok := s.cacheKeyFor(req, &multimodal, nil, "gpt-4o", false); ok {
		t.Fatal("multimodal request must not be cacheable")
	}

	embed := httptest.NewRequest("POST", "/v1/embeddings", nil)
	if _, ok := s.cacheKeyFor(embed, &base, nil, "gpt-4o", false); ok {
		t.Fatal("non-chat endpoint must not be cacheable")
	}

	// Isolation dimensions: different credentials / tenants must produce different keys.
	reqA := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	reqA.Header.Set("Authorization", "Bearer token-a")
	reqA.Header.Set("X-Tenant-Id", "tenant-a")
	reqB := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	reqB.Header.Set("Authorization", "Bearer token-b")
	reqB.Header.Set("X-Tenant-Id", "tenant-b")
	keyA, _ := s.cacheKeyFor(reqA, &base, nil, "gpt-4o", false)
	keyB, _ := s.cacheKeyFor(reqB, &base, nil, "gpt-4o", false)
	if keyA == keyB {
		t.Fatal("cache key must isolate credentials and tenants")
	}
}

func TestCacheDisabledIsNoop(t *testing.T) {
	s := newCacheTestService(t, false)
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r := &protocol.CanonicalRequest{Model: "gpt-4o", Messages: []map[string]any{{"role": "user", "content": "hi"}}}
	if _, ok := s.cacheKeyFor(req, r, nil, "gpt-4o", false); ok {
		t.Fatal("disabled cache must not be cacheable")
	}
	s.cacheStore("k", []byte(`{"ok":true}`))
	if _, hit := s.cacheLookup("k", "gpt-4o"); hit {
		t.Fatal("disabled cache must not return entries")
	}
}

func TestCacheStoreAndLookupStats(t *testing.T) {
	s := newCacheTestService(t, true)
	body := []byte(`{"id":"cached","usage":{"prompt_tokens":100,"completion_tokens":50}}`)
	s.cacheStore("key-1", body)

	got, hit := s.cacheLookup("key-1", "gpt-4o")
	if !hit || string(got) != string(body) {
		t.Fatalf("expected cache hit with original body, got hit=%v body=%s", hit, got)
	}
	stats := s.ResponseCacheStats()
	if !stats.Enabled {
		t.Fatal("stats should report enabled cache")
	}
	if stats.HitCount != 1 || stats.SavedTokens != 150 || stats.SavedCostMicro <= 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
