package mcp

import (
	"errors"
	"testing"
)

func TestToolCatalogRegisterDeduplicates(t *testing.T) {
	catalog := NewToolCatalog()
	if !catalog.Register("srv", UpstreamTool{Name: "echo", Description: "first"}) {
		t.Fatal("expected first registration to succeed")
	}
	if catalog.Register("srv", UpstreamTool{Name: "echo", Description: "second"}) {
		t.Fatal("expected duplicate registration to be rejected")
	}
	entries := catalog.List()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].Tool.Description != "first" {
		t.Fatalf("duplicate overwrote existing tool: %q", entries[0].Tool.Description)
	}
}

func TestToolCatalogFind(t *testing.T) {
	catalog := NewToolCatalog()
	catalog.Register("alpha", UpstreamTool{Name: "echo"})
	catalog.Register("beta", UpstreamTool{Name: "ping"})

	if got := catalog.Find("alpha"); len(got) != 1 || got[0].Tool.Name != "echo" {
		t.Fatalf("Find by server failed: %+v", got)
	}
	if got := catalog.Find("ping"); len(got) != 1 || got[0].Server != "beta" {
		t.Fatalf("Find by tool failed: %+v", got)
	}
	if got := catalog.Find("alpha__echo"); len(got) != 1 {
		t.Fatalf("Find by namespaced name failed: %+v", got)
	}
	if got := catalog.Find("missing"); len(got) != 0 {
		t.Fatalf("expected no match, got %+v", got)
	}
	if got := catalog.Find(""); len(got) != 0 {
		t.Fatalf("expected empty query to match nothing, got %+v", got)
	}
}

func TestCapabilityNegotiatorUnsupported(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: false}))

	if _, err := router.FindTools("alpha"); !errors.Is(err, ErrCapabilityUnsupported) {
		t.Fatalf("FindTools: expected ErrCapabilityUnsupported, got %v", err)
	}
	if err := router.CallTool("alpha", "echo", func() error { return nil }); !errors.Is(err, ErrCapabilityUnsupported) {
		t.Fatalf("CallTool: expected ErrCapabilityUnsupported, got %v", err)
	}
}

func TestCapabilityNegotiatorSupported(t *testing.T) {
	neg := NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true})
	if !neg.Supported() {
		t.Fatal("expected Supported() true")
	}
	if !neg.DynamicDiscovery() {
		t.Fatal("expected DynamicDiscovery() true")
	}
}

func TestWhitelistDefaultDeny(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))

	if router.IsAllowed("srv", "echo") {
		t.Fatal("expected default deny for unlisted server")
	}
	router.SetWhitelist("srv", []string{"echo"})
	if !router.IsAllowed("srv", "echo") {
		t.Fatal("expected whitelisted tool to be allowed")
	}
	if router.IsAllowed("srv", "ping") {
		t.Fatal("expected non-whitelisted tool to be denied")
	}
	if router.IsAllowed("other", "echo") {
		t.Fatal("expected tool denied for a different server")
	}
}

func TestCallToolAllowsAllWhenWhitelistNotSet(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))

	if router.WhitelistEnabled() {
		t.Fatal("whitelist should be disabled until configured")
	}
	ran := false
	if err := router.CallTool("srv", "anything", func() error { ran = true; return nil }); err != nil {
		t.Fatalf("expected legacy allow-all behavior, got %v", err)
	}
	if !ran {
		t.Fatal("expected the call to run when no whitelist is configured")
	}
}

func TestCallToolStatsAccumulate(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))

	if err := router.CallTool("srv", "echo", func() error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := router.CallTool("srv", "echo", func() error { return errors.New("boom") }); err == nil {
		t.Fatal("expected the handler error to be returned")
	}

	stats := router.Stats("srv", "echo")
	if stats.Calls != 2 {
		t.Fatalf("expected 2 calls, got %d", stats.Calls)
	}
	if stats.Errors != 1 {
		t.Fatalf("expected 1 error, got %d", stats.Errors)
	}
	if stats.DurationMs < 0 {
		t.Fatalf("expected non-negative duration, got %d", stats.DurationMs)
	}
}

func TestCallToolEnforcesWhitelist(t *testing.T) {
	router := NewRouter(NewToolCatalog(), NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))
	router.SetWhitelist("srv", []string{"echo"})

	if err := router.CallTool("srv", "ping", func() error { return nil }); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("expected ErrToolNotAllowed, got %v", err)
	}

	ran := false
	if err := router.CallTool("srv", "echo", func() error { ran = true; return nil }); err != nil {
		t.Fatalf("expected allowed call to succeed, got %v", err)
	}
	if !ran {
		t.Fatal("expected allowed call to run")
	}
}

func TestAuthorize(t *testing.T) {
	router := NewRouter(nil, NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))

	if err := router.Authorize("srv", "echo", func(server, tool string) bool {
		return server == "srv" && tool == "echo"
	}); err != nil {
		t.Fatalf("expected authorization to pass, got %v", err)
	}

	if err := router.Authorize("srv", "echo", func(string, string) bool { return false }); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("expected ErrToolNotAllowed, got %v", err)
	}
}

func TestAuthorizeStatsAccumulate(t *testing.T) {
	router := NewRouter(nil, NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))
	allow := func(string, string) bool { return true }
	deny := func(string, string) bool { return false }

	for i := 0; i < 3; i++ {
		if err := router.Authorize("srv", "echo", allow); err != nil {
			t.Fatalf("expected allowed call, got %v", err)
		}
	}
	if err := router.Authorize("srv", "echo", deny); !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("expected denied call, got %v", err)
	}
	router.RecordRetry("srv", "echo")

	stats := router.Stats("srv", "echo")
	if stats.Calls != 4 {
		t.Fatalf("expected 4 calls, got %d", stats.Calls)
	}
	if stats.Errors != 1 {
		t.Fatalf("expected 1 error, got %d", stats.Errors)
	}
	if stats.Retries != 1 {
		t.Fatalf("expected 1 retry, got %d", stats.Retries)
	}
	if stats.DurationMs < 0 {
		t.Fatalf("expected non-negative duration, got %d", stats.DurationMs)
	}

	if unknown := router.Stats("srv", "unknown"); unknown != (ToolStats{}) {
		t.Fatalf("expected zero stats for unknown tool, got %+v", unknown)
	}
}
