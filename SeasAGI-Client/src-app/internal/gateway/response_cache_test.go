package gateway

import (
	"net/http"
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
	if _, ok := s.cacheKeyFor(req, &base, withTools, "gpt-4o", false); !ok {
		t.Fatal("tools request must be cacheable under the tools-fingerprinted v2 key")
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

	// MAG-8: a hit counts one request, zero quota/cost, and audit-only tokens.
	s.cacheMu.Lock()
	acc := s.cacheHitAccount
	s.cacheMu.Unlock()
	if acc.RequestCount != 1 || acc.TokenQuota != 0 || acc.CostBudget != 0 {
		t.Fatalf("unexpected cache-hit accounting: %+v", acc)
	}
	if acc.AuditTokens != 150 {
		t.Fatalf("audit tokens = %d, want 150", acc.AuditTokens)
	}
}

// MAG-8: same request produces the same key; no tools keeps a stable key.
func TestCacheKeyV2StableAcrossIdenticalRequests(t *testing.T) {
	s := newCacheTestService(t, true)
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	base := protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []map[string]any{{"role": "user", "content": "hello"}},
		Extra:    map[string]any{},
	}
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hello"}}}

	keyA, okA := s.cacheKeyFor(req, &base, body, "gpt-4o", false)
	keyB, okB := s.cacheKeyFor(req, &base, body, "gpt-4o", false)
	if !okA || !okB || keyA == "" || keyA != keyB {
		t.Fatalf("identical requests must yield the same key: %q vs %q (ok=%v/%v)", keyA, keyB, okA, okB)
	}

	// No tools: empty and absent tools must compose the same key.
	noToolsA := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{Extra: map[string]any{}}, nil)
	noToolsB := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{}, map[string]any{})
	if noToolsA != noToolsB || noToolsA == "" {
		t.Fatalf("no-tools requests must keep a stable key: %q vs %q", noToolsA, noToolsB)
	}
}

// MAG-8 / unified security threshold: cache hits must be strictly isolated by caller credential, tenant, and user,
// and an identical request across tenants or users must not reuse another party's response.
func TestCacheDoesNotCrossTenantsOrUsers(t *testing.T) {
	s := newCacheTestService(t, true)
	base := &protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []map[string]any{{"role": "user", "content": "hello"}},
		Extra:    map[string]any{},
	}
	newReq := func(token, tenant, user string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Tenant-Id", tenant)
		r.Header.Set("X-User-Id", user)
		return r
	}
	body := []byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5}}`)

	keyA, ok := s.cacheKeyFor(newReq("token-a", "tenant-a", "user-1"), base, nil, "gpt-4o", false)
	if !ok {
		t.Fatal("plain text non-stream chat should be cacheable")
	}
	s.cacheStore(keyA, body)

	keySame, _ := s.cacheKeyFor(newReq("token-a", "tenant-a", "user-1"), base, nil, "gpt-4o", false)
	if got, hit := s.cacheLookup(keySame, "gpt-4o"); !hit || string(got) != string(body) {
		t.Fatalf("identical principal must hit the cache: hit=%v body=%s", hit, got)
	}

	keyTenant, _ := s.cacheKeyFor(newReq("token-a", "tenant-b", "user-1"), base, nil, "gpt-4o", false)
	if _, hit := s.cacheLookup(keyTenant, "gpt-4o"); hit {
		t.Fatal("cross-tenant lookup must not reuse another tenant's response")
	}

	keyUser, _ := s.cacheKeyFor(newReq("token-a", "tenant-a", "user-2"), base, nil, "gpt-4o", false)
	if _, hit := s.cacheLookup(keyUser, "gpt-4o"); hit {
		t.Fatal("cross-user lookup must not reuse another user's response")
	}
}

// MAG-8: a tools schema change must change the key.
func TestCacheKeyV2ChangesWithToolsSchema(t *testing.T) {
	s := newCacheTestService(t, true)
	toolsA := sampleTools()
	toolsB := sampleTools()
	toolsB[0].(map[string]any)["function"].(map[string]any)["description"] = "Get current weather (v2)"

	keyA := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{Extra: map[string]any{"tools": toolsA}}, nil)
	keyB := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{Extra: map[string]any{"tools": toolsB}}, nil)
	if keyA == keyB {
		t.Fatal("tools schema change must change the cache key")
	}

	// Raw-body tools must be picked up when the canonical request carries none.
	rawA := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{}, map[string]any{"tools": toolsA})
	rawB := s.cacheKeyV2("base-key", &protocol.CanonicalRequest{}, map[string]any{"tools": toolsB})
	if rawA == rawB {
		t.Fatal("raw-body tools schema change must change the cache key")
	}
	if rawA != keyA {
		t.Fatal("canonical and raw-body tools must compose the same key")
	}
}
