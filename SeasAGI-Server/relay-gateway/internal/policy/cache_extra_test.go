package policy

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Token resolution order: INTERNAL_API_TOKEN first, then ADMIN_SECRET, and empty when both are missing (fail-closed).
func TestInternalTokenResolutionOrder(t *testing.T) {
	t.Run("prefers internal token", func(t *testing.T) {
		t.Setenv("INTERNAL_API_TOKEN", "internal")
		t.Setenv("ADMIN_SECRET", "admin")
		if got := internalToken(); got != "internal" {
			t.Fatalf("internalToken() = %q, want internal", got)
		}
	})

	t.Run("falls back to admin secret", func(t *testing.T) {
		t.Setenv("INTERNAL_API_TOKEN", "  ")
		t.Setenv("ADMIN_SECRET", " admin ")
		if got := internalToken(); got != "admin" {
			t.Fatalf("internalToken() = %q, want admin", got)
		}
	})

	t.Run("empty when neither is configured", func(t *testing.T) {
		t.Setenv("INTERNAL_API_TOKEN", "")
		t.Setenv("ADMIN_SECRET", "")
		if got := internalToken(); got != "" {
			t.Fatalf("internalToken() = %q, want empty", got)
		}
	})
}

// InitCache must cover env var resolution (valid/invalid) and the platform address default.
func TestInitCacheReadsEnvironment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"channel_id":"c1","provider_type":"openai","base_url":"https://example.invalid","enabled":true,"models":["m"],"sort_order":1}]}`))
	}))
	defer srv.Close()

	t.Setenv("INTERNAL_API_TOKEN", "tok")
	t.Setenv("ADMIN_SECRET", "")
	t.Setenv("PLATFORM_API_URL", srv.URL)
	t.Setenv("POLICY_CACHE_SEC", "120")

	InitCache()
	if globalCache == nil {
		t.Fatal("globalCache should be initialized")
	}
	if globalCache.refreshInterval != 120*time.Second {
		t.Fatalf("refreshInterval = %v, want 120s", globalCache.refreshInterval)
	}
	if globalCache.platformAPIURL != srv.URL {
		t.Fatalf("platformAPIURL = %q, want %q", globalCache.platformAPIURL, srv.URL)
	}

	// Trigger one refresh directly to avoid depending on the timing of the background goroutine.
	globalCache.refreshChannels()
	if channels := GetChannels(); len(channels) != 1 || channels[0].ChannelID != "c1" {
		t.Fatalf("channels = %+v, want one channel c1", channels)
	}

	t.Run("invalid duration falls back to 60s", func(t *testing.T) {
		t.Setenv("POLICY_CACHE_SEC", "abc")
		InitCache()
		if globalCache.refreshInterval != 60*time.Second {
			t.Fatalf("refreshInterval = %v, want 60s", globalCache.refreshInterval)
		}
	})

	t.Run("default platform url", func(t *testing.T) {
		t.Setenv("PLATFORM_API_URL", "")
		InitCache()
		if globalCache.platformAPIURL != "http://127.0.0.1:9318" {
			t.Fatalf("platformAPIURL = %q, want default", globalCache.platformAPIURL)
		}
	})
}

// Every error branch of refreshChannels must return safely without polluting the existing snapshot.
func TestRefreshChannelsErrorPaths(t *testing.T) {
	t.Setenv("INTERNAL_API_TOKEN", "tok")

	t.Run("bad request url", func(t *testing.T) {
		c := &Cache{platformAPIURL: "://bad", refreshInterval: time.Minute}
		c.refreshChannels()
		if c.channels != nil {
			t.Fatalf("channels should remain nil, got %+v", c.channels)
		}
	})

	t.Run("non-200 status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		c := &Cache{platformAPIURL: srv.URL, refreshInterval: time.Minute}
		c.refreshChannels()
		if c.channels != nil {
			t.Fatalf("channels should remain nil, got %+v", c.channels)
		}
	})

	t.Run("invalid json body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not-json"))
		}))
		defer srv.Close()

		c := &Cache{platformAPIURL: srv.URL, refreshInterval: time.Minute}
		c.refreshChannels()
		if c.channels != nil {
			t.Fatalf("channels should remain nil, got %+v", c.channels)
		}
	})

	t.Run("transport failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()

		c := &Cache{platformAPIURL: url, refreshInterval: time.Minute}
		c.refreshChannels()
		if c.channels != nil {
			t.Fatalf("channels should remain nil, got %+v", c.channels)
		}
	})
}

// The background ticker must refresh periodically too: a short interval is used here to verify the loop body runs.
func TestRefreshLoopRefreshesOnTicker(t *testing.T) {
	t.Setenv("INTERNAL_API_TOKEN", "tok")

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"channel_id":"c1","provider_type":"openai","base_url":"https://example.invalid","enabled":true,"models":["m"],"sort_order":1}]}`))
	}))
	// The loop has no exit channel; letting the process exit at test end is enough, and it is not closed explicitly to avoid refresh errors spamming the log.

	c := &Cache{platformAPIURL: srv.URL, refreshInterval: 20 * time.Millisecond}
	go c.refreshLoop()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hits.Load() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected at least 2 refreshes, got %d", hits.Load())
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.channels) != 1 || c.channels[0].ChannelID != "c1" {
		t.Fatalf("unexpected snapshot: %+v", c.channels)
	}
}
