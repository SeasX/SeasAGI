package health

import (
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
)

// newIsolatedStore points HOME at a temp directory so health-check cases do not pollute the real channel store.
func newIsolatedStore(t *testing.T) *channel.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	s, err := channel.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

// checkOne must cover the anthropic / gemini / default probe shapes, plus the failure and rate-limit branches.
func TestCheckOneProviderProbes(t *testing.T) {
	t.Run("anthropic sends x-api-key and version", func(t *testing.T) {
		var gotPath, gotKey, gotVersion, gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotKey = r.Header.Get("x-api-key")
			gotVersion = r.Header.Get("anthropic-version")
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, code, errStr := c.checkOne("Anthropic", srv.URL+"/", "secret-key")
		if !healthy || code != http.StatusOK || errStr != "" {
			t.Fatalf("unexpected result healthy=%v code=%d err=%q", healthy, code, errStr)
		}
		if gotPath != "/v1/models" || gotKey != "secret-key" || gotVersion != "2023-06-01" || gotAuth != "" {
			t.Fatalf("unexpected probe path=%q key=%q version=%q auth=%q", gotPath, gotKey, gotVersion, gotAuth)
		}
	})

	t.Run("anthropic without api key omits header", func(t *testing.T) {
		var gotKey string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotKey = r.Header.Get("x-api-key")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, _, _ := c.checkOne("claude-anthropic", srv.URL, "")
		if !healthy || gotKey != "" {
			t.Fatalf("unexpected result healthy=%v key=%q", healthy, gotKey)
		}
	})

	t.Run("gemini uses models endpoint with escaped key", func(t *testing.T) {
		var gotPath, gotKey string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotKey = r.URL.Query().Get("key")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, _, _ := c.checkOne("gemini", srv.URL, "a b")
		if !healthy || gotPath != "/models" || gotKey != "a b" {
			t.Fatalf("unexpected result healthy=%v path=%q key=%q", healthy, gotPath, gotKey)
		}
	})

	t.Run("vertex and google share gemini probe", func(t *testing.T) {
		for _, provider := range []string{"vertex", "google"} {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.WriteHeader(http.StatusOK)
			}))
			c := NewChecker(nil, time.Hour)
			healthy, _, _ := c.checkOne(provider, srv.URL, "")
			srv.Close()
			if !healthy || gotPath != "/models" {
				t.Fatalf("provider %q: healthy=%v path=%q", provider, healthy, gotPath)
			}
		}
	})

	t.Run("default provider sends bearer token", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, _, _ := c.checkOne("openai", srv.URL, "sk-key")
		if !healthy || gotAuth != "Bearer sk-key" {
			t.Fatalf("unexpected result healthy=%v auth=%q", healthy, gotAuth)
		}
	})

	t.Run("non-2xx is unhealthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, code, _ := c.checkOne("openai", srv.URL, "")
		if healthy || code != http.StatusInternalServerError {
			t.Fatalf("expected unhealthy 500, got healthy=%v code=%d", healthy, code)
		}
	})

	t.Run("429 is treated as healthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, code, _ := c.checkOne("openai", srv.URL, "")
		if !healthy || code != http.StatusTooManyRequests {
			t.Fatalf("expected healthy 429, got healthy=%v code=%d", healthy, code)
		}
	})

	t.Run("redirect is not followed", func(t *testing.T) {
		var followed atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/moved" {
				followed.Store(true)
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Redirect(w, r, "/moved", http.StatusFound)
		}))
		defer srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, code, _ := c.checkOne("openai", srv.URL, "")
		if !healthy || code != http.StatusFound {
			t.Fatalf("expected 302 healthy, got healthy=%v code=%d", healthy, code)
		}
		if followed.Load() {
			t.Fatal("health client must not follow redirects")
		}
	})

	t.Run("invalid base url returns error", func(t *testing.T) {
		c := NewChecker(nil, time.Hour)
		healthy, code, errStr := c.checkOne("openai", "://bad-url", "")
		if healthy || code != 0 || errStr == "" {
			t.Fatalf("expected request error, got healthy=%v code=%d err=%q", healthy, code, errStr)
		}
	})

	t.Run("transport failure returns error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()

		c := NewChecker(nil, time.Hour)
		healthy, code, errStr := c.checkOne("openai", url, "")
		if healthy || code != 0 || errStr == "" {
			t.Fatalf("expected transport error, got healthy=%v code=%d err=%q", healthy, code, errStr)
		}
	})
}

// checkAll marks a channel unhealthy only after three consecutive failures and skips disabled channels.
func TestCheckAllTracksConsecutiveFailures(t *testing.T) {
	store := newIsolatedStore(t)
	defer store.Close()

	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()

	var disabledHits atomic.Int32
	disabled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disabledHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer disabled.Close()

	store.AddChannel(channel.Channel{
		ChannelID: "good", ProviderType: "openai", BaseURL: good.URL, Enabled: true,
	})
	store.AddChannel(channel.Channel{
		ChannelID: "bad", ProviderType: "openai", BaseURL: bad.URL, Enabled: true,
		Health: channel.HealthStatus{Healthy: true},
	})
	store.AddChannel(channel.Channel{
		ChannelID: "disabled", ProviderType: "openai", BaseURL: disabled.URL, Enabled: false,
	})

	c := NewChecker(store, time.Hour)
	c.checkAll()

	if ch, _ := store.GetChannel("good"); !ch.Health.Healthy || ch.Health.ConsecFail != 0 || ch.Health.StatusCode != http.StatusOK {
		t.Fatalf("good channel health = %+v", ch.Health)
	}
	if ch, _ := store.GetChannel("bad"); !ch.Health.Healthy || ch.Health.ConsecFail != 1 {
		t.Fatalf("after 1 failure expected still healthy with consec_fail=1, got %+v", ch.Health)
	}

	c.checkAll()
	if ch, _ := store.GetChannel("bad"); !ch.Health.Healthy || ch.Health.ConsecFail != 2 {
		t.Fatalf("after 2 failures expected still healthy with consec_fail=2, got %+v", ch.Health)
	}

	c.checkAll()
	if ch, _ := store.GetChannel("bad"); ch.Health.Healthy || ch.Health.ConsecFail != 3 {
		t.Fatalf("after 3 failures expected unhealthy with consec_fail=3, got %+v", ch.Health)
	}

	if disabledHits.Load() != 0 {
		t.Fatalf("disabled channel should not be probed, got %d hits", disabledHits.Load())
	}
}

// The loop should also run one probe right after being started.
func TestStartRunsChecks(t *testing.T) {
	store := newIsolatedStore(t)
	defer store.Close()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	store.AddChannel(channel.Channel{
		ChannelID: "ch", ProviderType: "openai", BaseURL: srv.URL, Enabled: true,
	})

	c := NewChecker(store, 20*time.Millisecond)
	c.Start()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if hits.Load() > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.Stop()

	if hits.Load() == 0 {
		t.Fatal("expected at least one health check after Start")
	}
}
