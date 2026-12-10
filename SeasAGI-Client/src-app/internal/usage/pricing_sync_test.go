package usage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// modelsDevFixture mimics the shape of https://models.dev/api.json. All
// tests serve it from httptest; none reach the public internet.
const modelsDevFixture = `{
  "openai": {
    "id": "openai",
    "models": {
      "gpt-5": {"id": "gpt-5", "family": "gpt", "modalities": {"input": ["text"], "output": ["text"]},
        "cost": {"input": 1.25, "output": 10, "cache_read": 0.125}},
      "gpt-4o": {"id": "gpt-4o", "family": "gpt", "modalities": {"output": ["text"]},
        "cost": {"input": 2.1, "output": 8.4}},
      "o3": {"id": "o3", "family": "o", "modalities": {"output": ["text"]},
        "cost": {"input": 2, "output": 8, "cache_read": 0.5, "reasoning": 8}},
      "text-embedding-3-small": {"id": "text-embedding-3-small", "family": "text-embedding", "modalities": {"output": ["text"]},
        "cost": {"input": 0.02, "output": 0}},
      "gpt-embed-x": {"id": "gpt-embed-x", "family": "gpt", "modalities": {"output": ["text"]},
        "cost": {"input": 0.1, "output": 0}},
      "gpt-image-1": {"id": "gpt-image-1", "family": "gpt-image", "modalities": {"output": ["image"]},
        "cost": {"input": 5, "output": 40}},
      "gpt-free": {"id": "gpt-free", "family": "gpt", "modalities": {"output": ["text"]},
        "cost": {"input": 0, "output": 0}},
      "gpt-nocost": {"id": "gpt-nocost", "family": "gpt", "modalities": {"output": ["text"]}}
    }
  },
  "anthropic": {
    "models": {
      "claude-sonnet-4-5": {"id": "claude-sonnet-4-5", "family": "claude-sonnet", "modalities": {"output": ["text"]},
        "cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}},
      "claude-sonnet-4-5-20250929": {"id": "claude-sonnet-4-5-20250929", "family": "claude-sonnet", "modalities": {"output": ["text"]},
        "cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}},
      "claude-tiny": {"id": "Claude-Tiny", "family": "claude-haiku", "modalities": {"output": ["text"]},
        "cost": {"input": 0.0000005, "output": 0.075}}
    }
  },
  "google": {
    "models": {
      "llama-on-vertex": {"id": "llama-3.1-405b", "family": "llama", "modalities": {"output": ["text"]},
        "cost": {"input": 5, "output": 16}},
      "gemini-2.5-flash": {"id": "gemini-2.5-flash", "family": "gemini-flash", "modalities": {"input": ["text", "image"], "output": ["text"]},
        "cost": {"input": 0.3, "output": 2.5, "input_audio": 1}}
    }
  },
  "some-reseller": {
    "models": {
      "gpt-5": {"id": "gpt-5", "family": "gpt", "modalities": {"output": ["text"]},
        "cost": {"input": 99, "output": 99}}
    }
  }
}`

func newFixtureServer(t *testing.T, body string, hits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			atomic.AddInt32(hits, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestSyncer(t *testing.T, srvURL string) (*PricingSyncer, *PriceCatalog, string) {
	t.Helper()
	cat := NewPriceCatalog()
	cachePath := filepath.Join(t.TempDir(), "pricing_cache.json")
	s := NewPricingSyncer(cat, cachePath, nil)
	s.SetConfig(PricingSyncConfig{URL: srvURL, Timeout: 5 * time.Second})
	return s, cat, cachePath
}

func TestParseModelsDevPrices_FiltersAndConverts(t *testing.T) {
	models, err := parseModelsDevPrices([]byte(modelsDevFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := make(map[string]ModelPricing, len(models))
	for _, m := range models {
		got[m.Model] = m
	}
	for _, excluded := range []string{
		"text-embedding-3-small", // family does not belong to openai's own prefixes
		"gpt-embed-x",            // embedding model
		"gpt-image-1",            // no text output
		"gpt-free",               // no price at all
		"gpt-nocost",             // cost block missing
		"llama-3.1-405b",         // third-party model hosted by google
	} {
		if _, ok := got[excluded]; ok {
			t.Errorf("%s should have been filtered out", excluded)
		}
	}
	want := map[string]ModelPricing{
		"gpt-5":  {Model: "gpt-5", InputMicroPer1M: 1_250_000, OutputMicroPer1M: 10_000_000, CacheReadMicroPer1M: 125_000},
		"gpt-4o": {Model: "gpt-4o", InputMicroPer1M: 2_100_000, OutputMicroPer1M: 8_400_000},
		"o3":     {Model: "o3", InputMicroPer1M: 2_000_000, OutputMicroPer1M: 8_000_000, CacheReadMicroPer1M: 500_000, ReasoningMicroPer1M: 8_000_000},
		"claude-sonnet-4-5": {Model: "claude-sonnet-4-5", InputMicroPer1M: 3_000_000, OutputMicroPer1M: 15_000_000,
			CacheReadMicroPer1M: 300_000, CacheWrite5mMicroPer1M: 3_750_000},
		"claude-sonnet-4-5-20250929": {Model: "claude-sonnet-4-5-20250929", InputMicroPer1M: 3_000_000, OutputMicroPer1M: 15_000_000,
			CacheReadMicroPer1M: 300_000, CacheWrite5mMicroPer1M: 3_750_000},
		// Exact decimal conversion: 0.0000005 USD rounds half-up to 1 micro, 0.075 is exactly 75000.
		"claude-tiny":      {Model: "claude-tiny", InputMicroPer1M: 1, OutputMicroPer1M: 75_000},
		"gemini-2.5-flash": {Model: "gemini-2.5-flash", InputMicroPer1M: 300_000, OutputMicroPer1M: 2_500_000, AudioMicroPer1M: 1_000_000},
	}
	if len(got) != len(want) {
		t.Errorf("got %d models, want %d: %+v", len(got), len(want), models)
	}
	for id, w := range want {
		if g, ok := got[id]; !ok || g != w {
			t.Errorf("%s: got %+v, want %+v", id, g, w)
		}
	}
	// The reseller's gpt-5 markup must not leak in.
	if got["gpt-5"].InputMicroPer1M == 99_000_000 {
		t.Error("non-developer provider price was used")
	}
}

func TestParseModelsDevPrices_Errors(t *testing.T) {
	if _, err := parseModelsDevPrices([]byte("not json")); err == nil {
		t.Error("expected error for invalid JSON")
	}
	if _, err := parseModelsDevPrices([]byte(`{"mistral":{"models":{}}}`)); err == nil {
		t.Error("expected error when no usable prices are present")
	}
}

func TestUSDDecimalToMicro(t *testing.T) {
	cases := map[string]int64{
		"":          0,
		"0":         0,
		"-1":        0,
		"0.1":       100_000,
		"0.075":     75_000,
		"2.5":       2_500_000,
		"1e-3":      1_000,
		"0.0000004": 0,
		"0.0000005": 1,
		"15.000001": 15_000_001,
	}
	for in, want := range cases {
		got, err := usdDecimalToMicro(json.Number(in))
		if err != nil || got != want {
			t.Errorf("usdDecimalToMicro(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := usdDecimalToMicro(json.Number("abc")); err == nil {
		t.Error("expected error for a non-numeric price")
	}
}

func TestSyncNow_UpdatesCatalogAndCache(t *testing.T) {
	srv := newFixtureServer(t, modelsDevFixture, nil)
	s, cat, cachePath := newTestSyncer(t, srv.URL)
	var updated int32
	s.OnUpdate(func() { atomic.AddInt32(&updated, 1) })

	st, err := s.SyncNow(context.Background())
	if err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if st.OnlineModelCount != 7 || st.LastUpdatedAt == "" || st.LastError != "" || st.Source != PricingSourceModelsDev {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.StaticModelCount != len(defaultPricing) {
		t.Errorf("static count = %d, want %d", st.StaticModelCount, len(defaultPricing))
	}
	if atomic.LoadInt32(&updated) != 1 {
		t.Errorf("OnUpdate fired %d times, want 1", updated)
	}

	p, layer, ok := cat.Lookup("gpt-4o")
	if !ok || layer != PriceLayerOnline || p.InputMicroPer1M != 2_100_000 {
		t.Fatalf("gpt-4o = %+v (%s, %v), want online 2.1 USD", p, layer, ok)
	}

	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("cache permissions = %v, want 0600", info.Mode().Perm())
	}
	var cache PricingCache
	data, _ := os.ReadFile(cachePath)
	if err := json.Unmarshal(data, &cache); err != nil {
		t.Fatalf("cache is not valid JSON: %v", err)
	}
	if cache.Source != PricingSourceModelsDev || cache.SourceURL != srv.URL || cache.LastUpdatedAt.IsZero() || len(cache.Models) != 7 {
		t.Errorf("unexpected cache header: source=%q url=%q updated=%v models=%d",
			cache.Source, cache.SourceURL, cache.LastUpdatedAt, len(cache.Models))
	}
}

func TestPricingCache_SurvivesOfflineRestart(t *testing.T) {
	srv := newFixtureServer(t, modelsDevFixture, nil)
	s, _, cachePath := newTestSyncer(t, srv.URL)
	if _, err := s.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	srv.Close() // "offline" from here on

	cat := NewPriceCatalog()
	restarted := NewPricingSyncer(cat, cachePath, nil)
	restarted.SetConfig(PricingSyncConfig{URL: srv.URL, Timeout: time.Second})
	if cat.OnlineCount() != 7 {
		t.Fatalf("cache not loaded on restart: %d online models", cat.OnlineCount())
	}
	if p, layer, ok := cat.Lookup("claude-sonnet-4-5"); !ok || layer != PriceLayerOnline || p.CacheWrite5mMicroPer1M != 3_750_000 {
		t.Fatalf("cached price lost: %+v (%s, %v)", p, layer, ok)
	}

	// A failed sync keeps the cached snapshot and reports the error.
	st, err := restarted.SyncNow(context.Background())
	if err == nil {
		t.Fatal("expected sync against a closed server to fail")
	}
	if st.LastError == "" || st.OnlineModelCount != 7 || st.LastUpdatedAt == "" {
		t.Fatalf("failed sync must keep the previous snapshot: %+v", st)
	}
}

func TestSyncNow_BadResponsesKeepPreviousSnapshot(t *testing.T) {
	good := newFixtureServer(t, modelsDevFixture, nil)
	s, cat, cachePath := newTestSyncer(t, good.URL)
	if _, err := s.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	before, _ := os.ReadFile(cachePath)

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer failing.Close()
	empty := newFixtureServer(t, `{"openai":{"models":{}}}`, nil)

	for _, u := range []string{failing.URL, empty.URL, "http://example.com/api.json"} {
		s.SetConfig(PricingSyncConfig{URL: u, Timeout: time.Second})
		if _, err := s.SyncNow(context.Background()); err == nil {
			t.Errorf("%s: expected sync error", u)
		}
	}
	after, _ := os.ReadFile(cachePath)
	if string(before) != string(after) {
		t.Error("a failed sync must not overwrite the cache")
	}
	if cat.OnlineCount() != 7 {
		t.Errorf("online layer changed after failed syncs: %d", cat.OnlineCount())
	}
}

func TestSyncNow_RespectsTimeout(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(release)

	s, _, _ := newTestSyncer(t, slow.URL)
	s.SetConfig(PricingSyncConfig{URL: slow.URL, Timeout: 100 * time.Millisecond})
	start := time.Now()
	if _, err := s.SyncNow(context.Background()); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout not enforced, took %v", elapsed)
	}
}

func TestPricingSyncer_StartSyncsWhenEnabled(t *testing.T) {
	var hits int32
	srv := newFixtureServer(t, modelsDevFixture, &hits)
	s, cat, _ := newTestSyncer(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx, PricingSyncConfig{Enabled: true, URL: srv.URL, Timeout: 5 * time.Second})

	deadline := time.Now().Add(5 * time.Second)
	for cat.OnlineCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if cat.OnlineCount() == 0 {
		t.Fatal("startup sync did not run")
	}
	// The fresh snapshot schedules the next run a full interval away.
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("expected exactly one startup fetch, got %d", got)
	}
	st := s.Status()
	if !st.AutoSyncEnabled || st.NextSyncAt == "" || st.IntervalHours != 24 {
		t.Errorf("unexpected status after startup sync: %+v", st)
	}
}

func TestPricingSyncer_DisabledNeverTouchesNetwork(t *testing.T) {
	var hits int32
	srv := newFixtureServer(t, modelsDevFixture, &hits)
	s, _, _ := newTestSyncer(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx, PricingSyncConfig{Enabled: false, URL: srv.URL})
	time.Sleep(150 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("disabled auto sync made %d requests", got)
	}
	if st := s.Status(); st.AutoSyncEnabled || st.NextSyncAt != "" {
		t.Errorf("unexpected status while disabled: %+v", st)
	}

	// Turning it on at runtime triggers the sync without a restart.
	s.SetConfig(PricingSyncConfig{Enabled: true, URL: srv.URL, Timeout: 5 * time.Second})
	deadline := time.Now().Add(5 * time.Second)
	for atomic.LoadInt32(&hits) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt32(&hits) == 0 {
		t.Fatal("enabling auto sync did not trigger a fetch")
	}
}

func TestPricingSyncer_FreshCacheSkipsStartupFetch(t *testing.T) {
	var hits int32
	srv := newFixtureServer(t, modelsDevFixture, &hits)
	s, _, cachePath := newTestSyncer(t, srv.URL)
	if _, err := s.SyncNow(context.Background()); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	atomic.StoreInt32(&hits, 0)

	restarted := NewPricingSyncer(NewPriceCatalog(), cachePath, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restarted.Start(ctx, PricingSyncConfig{Enabled: true, URL: srv.URL})
	time.Sleep(150 * time.Millisecond)
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("fresh cache should not trigger a startup fetch, got %d", got)
	}
}

func TestPricingSyncConfig_Normalized(t *testing.T) {
	c := PricingSyncConfig{Interval: time.Minute}.normalized()
	if c.URL != DefaultPricingSyncURL || c.Interval != time.Hour || c.Timeout != DefaultPricingSyncTimeout {
		t.Errorf("unexpected normalized config: %+v", c)
	}
	if !strings.HasPrefix(DefaultPricingCachePath(), string(filepath.Separator)) && runtime.GOOS != "windows" {
		t.Errorf("cache path should be absolute: %q", DefaultPricingCachePath())
	}
}

// GLM appears under both Z.AI (USD list) and Zhipu AI (CNY converted at a
// floating rate). The USD list must win; Zhipu only fills models Z.AI lacks.
func TestParseModelsDevPrices_PrefersZAIOverZhipuAI(t *testing.T) {
	body := `{
  "zhipuai": {"models": {
    "glm-5": {"id": "glm-5", "family": "glm", "modalities": {"output": ["text"]}, "cost": {"input": 0.59758, "output": 2.68911}},
    "glm-cn-only": {"id": "glm-cn-only", "family": "glm", "modalities": {"output": ["text"]}, "cost": {"input": 0.1, "output": 0.2}}
  }},
  "zai": {"models": {
    "glm-5": {"id": "glm-5", "family": "glm", "modalities": {"output": ["text"]}, "cost": {"input": 1, "output": 3.2, "cache_read": 0.2}}
  }}
}`
	models, err := parseModelsDevPrices([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ModelPricing{}
	for _, m := range models {
		got[m.Model] = m
	}
	if p := got["glm-5"]; p.InputMicroPer1M != 1_000_000 || p.OutputMicroPer1M != 3_200_000 || p.CacheReadMicroPer1M != 200_000 {
		t.Errorf("glm-5 = %+v, want the Z.AI USD list price", p)
	}
	if _, ok := got["glm-cn-only"]; !ok {
		t.Errorf("glm-cn-only missing: Zhipu AI should fill models Z.AI does not list")
	}
}
