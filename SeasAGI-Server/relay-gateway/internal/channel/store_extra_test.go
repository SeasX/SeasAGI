package channel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Makes it easy to build a routable channel with basic health state.
func healthyChannel(id string, weight, priority int, models ...string) Channel {
	return Channel{
		ChannelID:    id,
		ProviderType: "openai",
		BaseURL:      "https://" + id + ".example.com",
		APIKey:       "sk-" + id,
		Enabled:      true,
		Models:       models,
		Weight:       weight,
		Priority:     priority,
		Health:       HealthStatus{Healthy: true},
	}
}

func TestNewStoreAndGlobalAccessors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	s, err := NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if s == nil {
		t.Fatal("NewStore returned nil")
	}
	if GetGlobalStore() != s {
		t.Fatal("GetGlobalStore does not return the store created by NewStore")
	}
	wantDB := filepath.Join(dir, ".seasagi", "relay-gateway.db")
	if got := s.DBPath(); got != wantDB {
		t.Fatalf("DBPath = %q, want %q", got, wantDB)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestStoreStatsListAndRemoval(t *testing.T) {
	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	store.AddChannel(healthyChannel("ch_b", 100, 0, "m1", "m2"))
	store.AddChannel(healthyChannel("ch_a", 50, 0, "m1"))
	store.AddChannel(healthyChannel("ch_c", 1, -1, "m1"))
	disabled := healthyChannel("ch_d", 10, 0, "m3")
	disabled.Enabled = false
	store.AddChannel(disabled)
	// When Weight<=0 reset it to the default 100.
	store.AddChannel(Channel{ChannelID: "ch_zero", Enabled: false})

	chZero, ok := store.GetChannel("ch_zero")
	if !ok || chZero.Weight != 100 {
		t.Fatalf("weight default not applied: %+v", chZero)
	}

	stats := store.GetStats()
	if stats["channels_total"] != 5 || stats["channels_enabled"] != 3 || stats["mappings_total"] != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// Same priority sorts by ascending ChannelID; different priorities sort by ascending priority.
	list := store.ListChannels()
	if len(list) != 5 {
		t.Fatalf("ListChannels len = %d, want 5", len(list))
	}
	if list[0].ChannelID != "ch_c" {
		t.Fatalf("expected highest priority first, got %q", list[0].ChannelID)
	}
	if list[1].ChannelID != "ch_a" || list[2].ChannelID != "ch_b" {
		t.Fatalf("unexpected same-priority ordering: %q, %q", list[1].ChannelID, list[2].ChannelID)
	}

	enabled := store.ListEnabledChannels()
	if len(enabled) != 3 {
		t.Fatalf("ListEnabledChannels len = %d, want 3", len(enabled))
	}
	// Same priority sorts by descending weight: ch_b(100) before ch_a(50).
	if enabled[1].ChannelID != "ch_b" || enabled[2].ChannelID != "ch_a" {
		t.Fatalf("unexpected weight ordering: %q, %q", enabled[1].ChannelID, enabled[2].ChannelID)
	}

	store.RemoveChannel("ch_b")
	if _, ok := store.GetChannel("ch_b"); ok {
		t.Fatal("channel not removed")
	}
	// Deleting a non-existent channel must not panic.
	store.RemoveChannel("missing")
}

func TestRestoreAndPolicyUpdates(t *testing.T) {
	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	store.AddChannel(Channel{
		ChannelID: "ch_1",
		Enabled:   false,
		Weight:    10,
		Priority:  1,
		Health:    HealthStatus{Healthy: false, ConsecFail: 5, Error: "boom"},
	})

	store.RestoreChannel("ch_1")
	ch, _ := store.GetChannel("ch_1")
	if !ch.Enabled || ch.Health.ConsecFail != 0 || ch.Health.Error != "" {
		t.Fatalf("RestoreChannel did not restore: %+v", ch)
	}

	enabled, readOnly := true, true
	store.UpdateChannelPolicy("ch_1", 0, 0, 25, &enabled, &readOnly)
	ch, _ = store.GetChannel("ch_1")
	if ch.Weight != 10 {
		t.Fatalf("weight should not change on non-positive input, got %d", ch.Weight)
	}
	if ch.Priority != 0 || ch.GrayPercent != 25 || !ch.Enabled || !ch.ReadOnly {
		t.Fatalf("policy not applied: %+v", ch)
	}

	// A nil pointer means keep it unchanged.
	store.UpdateChannelPolicy("ch_1", 42, -1, -1, nil, nil)
	ch, _ = store.GetChannel("ch_1")
	if ch.Weight != 42 || ch.Enabled != true || !ch.ReadOnly {
		t.Fatalf("policy with nil pointers changed state incorrectly: %+v", ch)
	}
	// A non-existent channel is a no-op.
	store.UpdateChannelPolicy("missing", 1, 1, 1, &enabled, &readOnly)

	updated := *ch
	updated.DisplayName = "updated"
	store.UpdateChannel(updated)
	ch, _ = store.GetChannel("ch_1")
	if ch.DisplayName != "updated" {
		t.Fatalf("UpdateChannel did not apply: %+v", ch)
	}
	// A non-existent channel is not added.
	store.UpdateChannel(Channel{ChannelID: "missing", DisplayName: "x"})
	if _, ok := store.GetChannel("missing"); ok {
		t.Fatal("UpdateChannel should not create channels")
	}

	store.RestoreChannel("missing")
}

func TestUpdateHealthTripsUnhealthyAtThreshold(t *testing.T) {
	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	store.AddChannel(healthyChannel("ch_1", 100, 0, "m1"))
	store.UpdateHealth("ch_1", HealthStatus{Healthy: true, StatusCode: 200, ConsecFail: 3})

	ch, _ := store.GetChannel("ch_1")
	if ch.Health.Healthy {
		t.Fatalf("consecutive failures >=3 must mark channel unhealthy: %+v", ch.Health)
	}
	if ch.LastCheck.IsZero() {
		t.Fatal("LastCheck should be updated")
	}
}

func TestResolveChannel(t *testing.T) {
	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	store.AddChannel(healthyChannel("ch_a", 50, 0, "m1"))
	store.AddChannel(healthyChannel("ch_b", 100, 0, "m1", "m2"))
	store.AddChannel(healthyChannel("ch_c", 1, -1, "m1"))
	store.AddChannel(Channel{ChannelID: "ch_readonly", Enabled: true, ReadOnly: true, Models: []string{"m1"}, Health: HealthStatus{Healthy: true}})
	store.AddChannel(Channel{ChannelID: "ch_unhealthy", Enabled: true, Models: []string{"m1"}, Health: HealthStatus{Healthy: false}})

	// Without a mapping, pick by priority then weight: ch_c has the highest priority.
	ch, upstream := store.ResolveChannel("m1")
	if ch == nil || ch.ChannelID != "ch_c" || upstream != "m1" {
		t.Fatalf("unexpected candidate resolution: %+v, %q", ch, upstream)
	}

	// A mapping wins, but falls back to candidate channels when the target channel is unavailable.
	store.AddMapping(ModelMapping{LogicalModel: "alias", ChannelID: "ch_a", UpstreamModel: "upstream-a"})
	ch, upstream = store.ResolveChannel("alias")
	if ch == nil || ch.ChannelID != "ch_a" || upstream != "upstream-a" {
		t.Fatalf("mapping not resolved: %+v, %q", ch, upstream)
	}

	// After hiding ch_c, pick ch_b by weight within the same priority.
	store.UpdateChannelPolicy("ch_c", 0, 0, 0, boolPtr(false), nil)
	ch, upstream = store.ResolveChannel("m1")
	if ch == nil || ch.ChannelID != "ch_b" || upstream != "m1" {
		t.Fatalf("weight ordering not applied: %+v, %q", ch, upstream)
	}

	if ch, upstream := store.ResolveChannel("nope"); ch != nil || upstream != "" {
		t.Fatalf("expected no resolution for unknown model, got %+v, %q", ch, upstream)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestLoadFromDisk(t *testing.T) {
	dir := t.TempDir()
	payload := map[string]interface{}{
		"channels": []map[string]interface{}{
			{"channel_id": "ch_disk", "provider_type": "openai", "base_url": "https://x", "enabled": true, "weight": 0, "health": map[string]interface{}{"healthy": true}},
		},
		"mappings": []ModelMapping{{LogicalModel: "alias", ChannelID: "ch_disk", UpstreamModel: "real"}},
	}
	raw, _ := json.Marshal(payload)
	if err := os.WriteFile(filepath.Join(dir, "relay-channels.json"), raw, 0644); err != nil {
		t.Fatalf("write seed file failed: %v", err)
	}

	store, err := newStoreAt(dir)
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	ch, ok := store.GetChannel("ch_disk")
	if !ok {
		t.Fatal("channel not loaded from disk")
	}
	if ch.Weight != 100 {
		t.Fatalf("weight default not applied on load: %d", ch.Weight)
	}
	if ch2, model := store.ResolveChannel("alias"); ch2 == nil || model != "real" {
		t.Fatalf("mapping not loaded from disk: %+v, %q", ch2, model)
	}
}

func TestLoadFromDiskIgnoresCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "relay-channels.json"), []byte("not-json"), 0644); err != nil {
		t.Fatalf("write corrupt file failed: %v", err)
	}

	store, err := newStoreAt(dir)
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	if stats := store.GetStats(); stats["channels_total"] != 0 {
		t.Fatalf("corrupt file must not load channels: %+v", stats)
	}
}

func TestSaveToDBNilAndClosedDatabase(t *testing.T) {
	// Returns immediately when the database is not initialized, without panicking.
	(&Store{}).saveToDB()

	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	store.AddChannel(healthyChannel("ch_1", 100, 0, "m1"))
	if err := store.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	// Returns safely after Begin fails because the database is closed.
	store.saveToDB()
}

func TestPersistLoopFlushesDirtyState(t *testing.T) {
	dir := t.TempDir()
	store, err := newStoreAt(dir)
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	store.AddChannel(healthyChannel("ch_tick", 100, 0, "m1"))

	// The persist loop flushes to the SQLite database; the legacy JSON file is
	// import-only now and is never written (credentials stay encrypted in the DB).
	deadline := time.Now().Add(3 * time.Second)
	for {
		var n int
		if err := store.db.QueryRow(`SELECT COUNT(*) FROM relay_channels WHERE channel_id = ?`, "ch_tick").Scan(&n); err == nil && n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("persist loop did not flush dirty state")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
}

func TestOrEmptyStringsAndEndpoints(t *testing.T) {
	if got := orEmptyStrings(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil slice should normalize to empty: %#v", got)
	}
	in := []string{"a"}
	if got := orEmptyStrings(in); len(got) != 1 || got[0] != "a" {
		t.Fatalf("non-nil slice must be returned: %#v", got)
	}

	if got := (catalogModel{}).normalizedEndpoints(); got != nil {
		t.Fatalf("nil metadata should yield nil endpoints: %#v", got)
	}
	if got := (catalogModel{Metadata: map[string]string{"endpoints": "  "}}).normalizedEndpoints(); got != nil {
		t.Fatalf("blank endpoints should yield nil: %#v", got)
	}
}

const testCatalogYAML = `version: 1
models:
  - name: m1
    display_name: Model One
    description: first model
    category: chat
    family: gpt
    provider: openai
    modality: chat
    context_window: 128000
    max_output_tokens: 4096
    input_price_usd_per_1m: 2.5
    output_price_usd_per_1m: 10
    metadata:
      endpoints: "chat/completions, responses"
    capabilities: [chat]
    aliases: [one]
`

func writeCatalog(t *testing.T, dir string) {
	t.Helper()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		t.Fatalf("create data dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "model-catalog.yaml"), []byte(testCatalogYAML), 0644); err != nil {
		t.Fatalf("write catalog failed: %v", err)
	}
}

func TestLoadModelCatalogAndMetadata(t *testing.T) {
	dir := t.TempDir()
	writeCatalog(t, dir)
	t.Chdir(dir)

	store, err := newStoreAt(t.TempDir())
	if err != nil {
		t.Fatalf("newStoreAt: %v", err)
	}
	defer store.Close()

	if err := store.LoadModelCatalog(); err != nil {
		t.Fatalf("LoadModelCatalog failed: %v", err)
	}

	meta := store.GetModelMetadata("m1")
	if meta == nil {
		t.Fatal("metadata not found after catalog load")
	}
	if meta["display_name"] != "Model One" {
		t.Fatalf("unexpected display_name: %v", meta["display_name"])
	}
	pricing, ok := meta["pricing"].(map[string]int64)
	if !ok || pricing["input_micro_per_1m"] != 2500000 || pricing["output_micro_per_1m"] != 10000000 {
		t.Fatalf("legacy pricing not normalized: %+v", meta["pricing"])
	}
	endpoints, ok := meta["endpoints"].([]string)
	if !ok || len(endpoints) != 2 {
		t.Fatalf("unexpected endpoints: %+v", meta["endpoints"])
	}

	if meta := store.GetModelMetadata("unknown"); meta != nil {
		t.Fatalf("expected nil metadata for unknown model, got %+v", meta)
	}
}

func TestLoadModelCatalogErrors(t *testing.T) {
	t.Run("file not found", func(t *testing.T) {
		t.Chdir(t.TempDir())
		store, err := newStoreAt(t.TempDir())
		if err != nil {
			t.Fatalf("newStoreAt: %v", err)
		}
		defer store.Close()
		if err := store.LoadModelCatalog(); err == nil {
			t.Fatal("expected error when catalog file is missing")
		}
	})

	t.Run("invalid yaml", func(t *testing.T) {
		dir := t.TempDir()
		dataDir := filepath.Join(dir, "data")
		if err := os.MkdirAll(dataDir, 0755); err != nil {
			t.Fatalf("create data dir failed: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "model-catalog.yaml"), []byte("models: ["), 0644); err != nil {
			t.Fatalf("write catalog failed: %v", err)
		}
		t.Chdir(dir)
		store, err := newStoreAt(t.TempDir())
		if err != nil {
			t.Fatalf("newStoreAt: %v", err)
		}
		defer store.Close()
		if err := store.LoadModelCatalog(); err == nil {
			t.Fatal("expected parse error for malformed yaml")
		}
	})

	t.Run("database not initialized", func(t *testing.T) {
		dir := t.TempDir()
		writeCatalog(t, dir)
		t.Chdir(dir)
		if err := (&Store{}).LoadModelCatalog(); err == nil {
			t.Fatal("expected error when database is not initialized")
		}
	})
}
