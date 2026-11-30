package discovery

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// newTestConfigService builds an isolated config service persisted under t.TempDir so
// tests never touch the user's real config file or keychain.
func newTestConfigService(t *testing.T) *config.Service {
	t.Helper()
	return config.NewServiceWithPath(config.AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
}

// stubChannelKey replaces the package-level keychain reader for the duration of a test.
// It is restored via t.Cleanup, so tests never depend on or mutate the real keychain.
func stubChannelKey(t *testing.T, key string, err error) {
	t.Helper()
	prev := getChannelKey
	getChannelKey = func(string) (string, error) { return key, err }
	t.Cleanup(func() { getChannelKey = prev })
}

// newModelsServer starts an httptest server that always replies with the given status and body.
func newModelsServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// saveCustomChannel stores a custom channel pointing at baseURL and returns its generated ID.
func saveCustomChannel(t *testing.T, cfgSvc *config.Service, baseURL string) string {
	t.Helper()
	id, err := cfgSvc.SaveCustomChannel(config.Channel{
		ProviderType: "openai",
		BaseURL:      baseURL,
	})
	if err != nil {
		t.Fatalf("SaveCustomChannel: %v", err)
	}
	return id
}

// ---------------------------------------------------------------------------
// TestConnectivity
// ---------------------------------------------------------------------------

func TestTestConnectivity_ChannelNotFound(t *testing.T) {
	svc := NewService(newTestConfigService(t))

	ok, err := svc.TestConnectivity("does-not-exist")
	if ok {
		t.Error("expected ok=false for unknown channel")
	}
	if err == nil {
		t.Fatal("expected error for unknown channel")
	}
}

func TestTestConnectivity_ProviderConfigError(t *testing.T) {
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, "http://127.0.0.1:1")
	stubChannelKey(t, "", errors.New("keychain unavailable"))

	svc := NewService(cfgSvc)
	ok, err := svc.TestConnectivity(id)
	if ok {
		t.Error("expected ok=false when provider config fails")
	}
	if err == nil {
		t.Fatal("expected error when provider config fails")
	}
}

func TestTestConnectivity_UpstreamFailure(t *testing.T) {
	srv := newModelsServer(t, http.StatusInternalServerError, "boom")
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	ok, err := svc.TestConnectivity(id)
	if ok {
		t.Error("expected ok=false on upstream 500")
	}
	if err == nil {
		t.Fatal("expected error on upstream 500")
	}

	ch, found := cfgSvc.GetChannel(id)
	if !found {
		t.Fatal("channel disappeared from config")
	}
	if ch.HealthStatus != "unhealthy" {
		t.Errorf("HealthStatus = %q, want unhealthy", ch.HealthStatus)
	}
}

func TestTestConnectivity_Success(t *testing.T) {
	srv := newModelsServer(t, http.StatusOK, `{"data":[{"id":"model-a"},{"id":"model-b"}]}`)
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	ok, err := svc.TestConnectivity(id)
	if err != nil {
		t.Fatalf("TestConnectivity returned error: %v", err)
	}
	if !ok {
		t.Error("expected ok=true on healthy upstream")
	}

	ch, found := cfgSvc.GetChannel(id)
	if !found {
		t.Fatal("channel disappeared from config")
	}
	if ch.HealthStatus != "healthy" {
		t.Errorf("HealthStatus = %q, want healthy", ch.HealthStatus)
	}
}

// ---------------------------------------------------------------------------
// DiscoverModels
// ---------------------------------------------------------------------------

func TestDiscoverModels_ChannelNotFound(t *testing.T) {
	svc := NewService(newTestConfigService(t))

	models, err := svc.DiscoverModels("does-not-exist")
	if models != nil {
		t.Errorf("expected nil models, got %v", models)
	}
	if err == nil {
		t.Fatal("expected error for unknown channel")
	}
}

func TestDiscoverModels_ProviderConfigError(t *testing.T) {
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, "http://127.0.0.1:1")
	stubChannelKey(t, "", errors.New("keychain unavailable"))

	svc := NewService(cfgSvc)
	models, err := svc.DiscoverModels(id)
	if models != nil {
		t.Errorf("expected nil models, got %v", models)
	}
	if err == nil {
		t.Fatal("expected error when provider config fails")
	}
}

func TestDiscoverModels_UpstreamNon2xx(t *testing.T) {
	srv := newModelsServer(t, http.StatusUnauthorized, "unauthorized")
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	models, err := svc.DiscoverModels(id)
	if models != nil {
		t.Errorf("expected nil models, got %v", models)
	}
	if err == nil {
		t.Fatal("expected error on upstream 401")
	}

	ch, _ := cfgSvc.GetChannel(id)
	if ch.HealthStatus != "unhealthy" {
		t.Errorf("HealthStatus = %q, want unhealthy", ch.HealthStatus)
	}
}

func TestDiscoverModels_InvalidJSON(t *testing.T) {
	srv := newModelsServer(t, http.StatusOK, "this-is-not-json")
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	models, err := svc.DiscoverModels(id)
	if models != nil {
		t.Errorf("expected nil models, got %v", models)
	}
	if err == nil {
		t.Fatal("expected decode error for invalid JSON")
	}

	ch, _ := cfgSvc.GetChannel(id)
	if ch.HealthStatus != "unhealthy" {
		t.Errorf("HealthStatus = %q, want unhealthy", ch.HealthStatus)
	}
}

func TestDiscoverModels_Success(t *testing.T) {
	srv := newModelsServer(t, http.StatusOK, `{"data":[{"id":"model-a"},{"id":"model-b"}]}`)
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	models, err := svc.DiscoverModels(id)
	if err != nil {
		t.Fatalf("DiscoverModels returned error: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2", len(models))
	}

	wantIDs := []string{"model-a", "model-b"}
	for i, m := range models {
		if m.ChannelID != id {
			t.Errorf("models[%d].ChannelID = %q, want %q", i, m.ChannelID, id)
		}
		if m.ModelID != wantIDs[i] {
			t.Errorf("models[%d].ModelID = %q, want %q", i, m.ModelID, wantIDs[i])
		}
		if m.ModelName != wantIDs[i] {
			t.Errorf("models[%d].ModelName = %q, want %q", i, m.ModelName, wantIDs[i])
		}
		if _, err := time.Parse(time.RFC3339, m.DiscoveredAt); err != nil {
			t.Errorf("models[%d].DiscoveredAt = %q is not RFC3339: %v", i, m.DiscoveredAt, err)
		}
	}

	ch, _ := cfgSvc.GetChannel(id)
	if ch.HealthStatus != "healthy" {
		t.Errorf("HealthStatus = %q, want healthy", ch.HealthStatus)
	}
	if len(ch.Models) != 2 || ch.Models[0] != "model-a" || ch.Models[1] != "model-b" {
		t.Errorf("channel Models = %v, want [model-a model-b]", ch.Models)
	}
}

func TestDiscoverModels_EmptyModels(t *testing.T) {
	srv := newModelsServer(t, http.StatusOK, `{"data":[]}`)
	cfgSvc := newTestConfigService(t)
	id := saveCustomChannel(t, cfgSvc, srv.URL)
	stubChannelKey(t, "", nil)

	svc := NewService(cfgSvc)
	models, err := svc.DiscoverModels(id)
	if err != nil {
		t.Fatalf("DiscoverModels returned error: %v", err)
	}
	if models == nil {
		t.Error("expected non-nil empty slice")
	}
	if len(models) != 0 {
		t.Errorf("len(models) = %d, want 0", len(models))
	}
}

// ---------------------------------------------------------------------------
// providerConfigFromChannel
// ---------------------------------------------------------------------------

func TestProviderConfigFromChannel_ExistingAPIKey(t *testing.T) {
	// A channel that already carries a key must not consult the keychain.
	stubChannelKey(t, "", errors.New("keychain must not be called"))

	cfg, err := providerConfigFromChannel(config.Channel{
		ChannelID:   "ch-1",
		ChannelType: "custom",
		APIKey:      "sk-direct",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.APIKey != "sk-direct" {
		t.Errorf("APIKey = %q, want sk-direct", cfg.APIKey)
	}
}

func TestProviderConfigFromChannel_KeychainSuccess(t *testing.T) {
	stubChannelKey(t, "sk-from-keychain", nil)

	cfg, err := providerConfigFromChannel(config.Channel{
		ChannelID:   "ch-2",
		ChannelType: "custom",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.APIKey != "sk-from-keychain" {
		t.Errorf("APIKey = %q, want sk-from-keychain", cfg.APIKey)
	}
}

func TestProviderConfigFromChannel_KeychainError(t *testing.T) {
	stubChannelKey(t, "", errors.New("keychain failure"))

	cfg, err := providerConfigFromChannel(config.Channel{
		ChannelID:   "ch-3",
		ChannelType: "custom",
	})
	if err == nil {
		t.Fatal("expected error when keychain read fails")
	}
	if cfg != nil {
		t.Errorf("expected nil config, got %v", cfg)
	}
}

func TestProviderConfigFromChannel_NonCustomNoKeychain(t *testing.T) {
	// Non-custom channels with no key must not consult the keychain.
	stubChannelKey(t, "should-not-be-read", errors.New("keychain must not be called"))

	cfg, err := providerConfigFromChannel(config.Channel{
		ChannelID:    "ch-4",
		ChannelType:  "platform",
		ProviderType: "openai",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.APIKey != "" {
		t.Errorf("APIKey = %q, want empty", cfg.APIKey)
	}
	if cfg.ChannelType != "platform" || cfg.ProviderType != "openai" {
		t.Errorf("unexpected config fields: %+v", cfg)
	}
}
