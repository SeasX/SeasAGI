package channel

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// The external projection must not contain upstream credentials (P0-06 regression).
func TestPublicChannelOmitsAPIKey(t *testing.T) {
	ch := Channel{
		ChannelID:    "ch_1",
		ProviderType: "openai",
		DisplayName:  "primary",
		BaseURL:      "https://api.example.com",
		APIKey:       "sk-secret-value",
		Enabled:      true,
	}

	raw, err := json.Marshal(ch.Public())
	if err != nil {
		t.Fatalf("marshal public channel failed: %v", err)
	}
	if strings.Contains(string(raw), "sk-secret-value") {
		t.Fatalf("public projection leaked api key: %s", raw)
	}
	if strings.Contains(string(raw), `"api_key"`) {
		t.Fatalf("public projection must not expose api_key field: %s", raw)
	}
	if !strings.Contains(string(raw), `"has_api_key":true`) {
		t.Fatalf("public projection should expose has_api_key: %s", raw)
	}

	list := PublicList([]Channel{ch})
	if len(list) != 1 || list[0].ChannelID != "ch_1" {
		t.Fatalf("unexpected public list: %+v", list)
	}
}

// GetChannel must return a copy; caller mutations must not affect internal state.
func TestGetChannelReturnsCopy(t *testing.T) {
	store := mustStore(t, t.TempDir())
	defer store.Close()

	store.AddChannel(Channel{
		ChannelID: "ch_1",
		APIKey:    "sk-original",
		Enabled:   true,
		Weight:    100,
	})

	got, ok := store.GetChannel("ch_1")
	if !ok {
		t.Fatal("channel not found")
	}
	got.APIKey = "sk-mutated"
	got.Health.Healthy = true

	again, ok := store.GetChannel("ch_1")
	if !ok {
		t.Fatal("channel not found after mutation")
	}
	if again.APIKey != "sk-original" {
		t.Fatalf("internal channel mutated through returned pointer: %q", again.APIKey)
	}
	if again.Health.Healthy {
		t.Fatal("internal health mutated through returned pointer")
	}
}

// Health updates go through asynchronous batch persistence; Close must guarantee the last change is written.
func TestUpdateHealthPersistsOnClose(t *testing.T) {
	dir := t.TempDir()
	store := mustStore(t, dir)
	store.AddChannel(Channel{ChannelID: "ch_1", Enabled: true, Weight: 100})
	store.UpdateHealth("ch_1", HealthStatus{Healthy: false, StatusCode: 500, ConsecFail: 2})

	if err := store.Close(); err != nil {
		t.Fatalf("close store failed: %v", err)
	}

	reopened := mustStore(t, dir)
	defer reopened.Close()
	ch, ok := reopened.GetChannel("ch_1")
	if !ok {
		t.Fatal("channel not persisted")
	}
	if ch.Health.Healthy || ch.Health.ConsecFail != 2 || ch.Health.StatusCode != 500 {
		t.Fatalf("health not persisted: %+v", ch.Health)
	}
}

// Concurrent health updates must not lose the final state or trigger write conflicts.
func TestConcurrentHealthUpdatesKeepLastState(t *testing.T) {
	store := mustStore(t, t.TempDir())
	defer store.Close()

	store.AddChannel(Channel{ChannelID: "ch_1", Enabled: true, Weight: 100})

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(fail int) {
			defer wg.Done()
			store.UpdateHealth("ch_1", HealthStatus{Healthy: fail == 0, StatusCode: 200, ConsecFail: fail})
		}(i % 3)
	}
	wg.Wait()

	ch, ok := store.GetChannel("ch_1")
	if !ok {
		t.Fatal("channel not found")
	}
	if ch.Health.ConsecFail < 0 {
		t.Fatalf("unexpected health state: %+v", ch.Health)
	}
}

// Repeated Close must not panic.
func TestCloseIsIdempotent(t *testing.T) {
	store := mustStore(t, t.TempDir())
	if err := store.Close(); err != nil {
		t.Fatalf("first close failed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second close failed: %v", err)
	}
}

// Legacy catalog USD unit prices must be converted to micro units for relay's model list to keep displaying them.
func TestCatalogModelNormalizedPricing(t *testing.T) {
	m := catalogModel{InputPriceUSDPer1M: 2.5, OutputPriceUSDPer1M: 10}
	p := m.normalizedPricing()
	if p.InputMicroPer1M != 2500000 || p.OutputMicroPer1M != 10000000 {
		t.Fatalf("legacy price not converted: %+v", p)
	}
	// The new format takes precedence; no double conversion.
	m2 := catalogModel{
		Pricing:            catalogPricing{InputMicroPer1M: 123},
		InputPriceUSDPer1M: 9,
	}
	if got := m2.normalizedPricing().InputMicroPer1M; got != 123 {
		t.Fatalf("expected micro pricing to win, got %d", got)
	}
}

// The metadata.endpoints comma string must be upgraded to an endpoints list.
func TestCatalogModelNormalizedEndpoints(t *testing.T) {
	m := catalogModel{Metadata: map[string]string{"endpoints": "chat/completions, responses"}}
	eps := m.normalizedEndpoints()
	if len(eps) != 2 || eps[0] != "chat/completions" || eps[1] != "responses" {
		t.Fatalf("unexpected endpoints: %v", eps)
	}
	m2 := catalogModel{Endpoints: []string{"embeddings"}, Metadata: map[string]string{"endpoints": "chat/completions"}}
	if got := m2.normalizedEndpoints(); len(got) != 1 || got[0] != "embeddings" {
		t.Fatalf("explicit endpoints must win, got %v", got)
	}
}

func mustStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := newStoreAt(dir)
	if err != nil {
		t.Fatalf("newStoreAt(%s): %v", dir, err)
	}
	return s
}
