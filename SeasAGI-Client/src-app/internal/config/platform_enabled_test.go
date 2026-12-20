package config

import "testing"

// R2-D3: a platform channel disabled by the user stays disabled across
// syncs, and SetPlatformChannelEnabled flips the stored flag.
func TestUpsertPlatformChannelsPreservesLocalEnabled(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	plat := []Channel{{ChannelID: "plat-1", BaseURL: "https://plat.example.com", Enabled: true}}
	if err := svc.UpsertPlatformChannels(plat); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := svc.SetPlatformChannelEnabled("plat-1", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	// Server still reports it enabled; the local choice must win.
	if err := svc.UpsertPlatformChannels(plat); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	ch, ok := svc.GetChannel("plat-1")
	if !ok {
		t.Fatal("platform channel missing after sync")
	}
	if ch.Enabled {
		t.Fatal("sync re-enabled a channel the user disabled")
	}
	if err := svc.SetPlatformChannelEnabled("plat-1", true); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	ch, _ = svc.GetChannel("plat-1")
	if !ch.Enabled {
		t.Fatal("SetPlatformChannelEnabled(true) did not stick")
	}
	if err := svc.SetPlatformChannelEnabled("missing", true); err == nil {
		t.Fatal("expected error for unknown platform channel")
	}
}
