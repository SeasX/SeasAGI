package config

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPricingSyncConfigDefaults(t *testing.T) {
	svc := newTestService(t)
	got := svc.GetPricingSyncConfig()
	want := PricingSyncConfig{Enabled: true, IntervalHours: 24, TimeoutSeconds: 30}
	if got != want {
		t.Fatalf("default pricing sync config = %+v, want %+v", got, want)
	}
}

func TestPricingSyncConfigRoundTripAndPersist(t *testing.T) {
	svc := newTestService(t)
	// Turning auto sync off (offline/privacy users) must stick.
	if err := svc.SetPricingSyncConfig(PricingSyncConfig{Enabled: false, IntervalHours: 0, URL: " https://mirror.example.com/api.json "}); err != nil {
		t.Fatalf("SetPricingSyncConfig: %v", err)
	}
	got := svc.GetPricingSyncConfig()
	if got.Enabled || got.IntervalHours != 24 || got.URL != "https://mirror.example.com/api.json" || got.TimeoutSeconds != 30 {
		t.Fatalf("unexpected config after save: %+v", got)
	}
	data, err := os.ReadFile(svc.path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var onDisk persistedState
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if onDisk.Config.PricingSync == nil || onDisk.Config.PricingSync.Enabled {
		t.Fatalf("pricing_sync not persisted as disabled: %+v", onDisk.Config.PricingSync)
	}

	// Bounds are clamped.
	if err := svc.SetPricingSyncConfig(PricingSyncConfig{Enabled: true, IntervalHours: 99999, TimeoutSeconds: 99999}); err != nil {
		t.Fatalf("SetPricingSyncConfig: %v", err)
	}
	if got := svc.GetPricingSyncConfig(); got.IntervalHours != 720 || got.TimeoutSeconds != 300 {
		t.Fatalf("bounds not applied: %+v", got)
	}
}

func TestPricingSyncConfigRejectsInsecureURL(t *testing.T) {
	svc := newTestService(t)
	for _, u := range []string{"http://mirror.example.com/api.json", "ftp://x/api.json", "https://user:pw@x/api.json"} {
		if err := svc.SetPricingSyncConfig(PricingSyncConfig{Enabled: true, URL: u}); err == nil {
			t.Errorf("%s: expected rejection", u)
		}
	}
	if err := svc.SetPricingSyncConfig(PricingSyncConfig{Enabled: true, URL: "http://127.0.0.1:8080/api.json"}); err != nil {
		t.Errorf("loopback mirror should be allowed: %v", err)
	}
}
