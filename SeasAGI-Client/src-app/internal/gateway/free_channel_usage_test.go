package gateway

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// newFreeChannelGateway builds a gateway whose config knows one Token-market free channel and
// one ordinary channel, without touching the real user config file.
func newFreeChannelGateway(t *testing.T) *Service {
	t.Helper()
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
	if _, err := cfgSvc.SaveCustomChannel(config.Channel{
		ChannelID:    "free-1",
		ChannelType:  "custom",
		ProviderType: "cerebras",
		DisplayName:  "Cerebras Free",
		BaseURL:      "https://free.example.com",
		Enabled:      true,
		ProviderSpecificConfig: map[string]string{
			"free_source": "token_market",
			"auth_type":   "none",
		},
	}); err != nil {
		t.Fatalf("seed free channel: %v", err)
	}
	if _, err := cfgSvc.SaveCustomChannel(config.Channel{
		ChannelID:    "paid-1",
		ChannelType:  "custom",
		ProviderType: "openai",
		DisplayName:  "Own Key",
		BaseURL:      "https://paid.example.com",
		Enabled:      true,
	}); err != nil {
		t.Fatalf("seed ordinary channel: %v", err)
	}
	return &Service{configSvc: cfgSvc}
}

func TestFreeChannelProviderFor(t *testing.T) {
	svc := newFreeChannelGateway(t)
	if got := svc.freeChannelProviderFor("free-1"); got != "cerebras" {
		t.Fatalf("free channel provider = %q, want cerebras", got)
	}
	if got := svc.freeChannelProviderFor("paid-1"); got != "" {
		t.Fatalf("ordinary channel provider = %q, want empty", got)
	}
	if got := svc.freeChannelProviderFor("missing"); got != "" {
		t.Fatalf("missing channel provider = %q, want empty", got)
	}
	if got := (&Service{}).freeChannelProviderFor("free-1"); got != "" {
		t.Fatalf("nil config provider = %q, want empty", got)
	}
}

func TestNotifyFreeChannelUsageCallsHook(t *testing.T) {
	svc := newFreeChannelGateway(t)
	got := make(chan string, 1)
	svc.SetFreeChannelUsageHook(func(providerID string) { got <- providerID })

	svc.notifyFreeChannelUsage("free-1")
	select {
	case provider := <-got:
		if provider != "cerebras" {
			t.Fatalf("hook provider = %q, want cerebras", provider)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hook was not called")
	}

	// An ordinary channel must never trigger the free-channel report.
	svc.notifyFreeChannelUsage("paid-1")
	select {
	case provider := <-got:
		t.Fatalf("hook called for ordinary channel: %q", provider)
	case <-time.After(100 * time.Millisecond):
	}
}

// R2-D5 pre-flight: with the quota hook reporting the free channel
// blocked, forwardRequest skips it and surfaces the quota error
// instead of dispatching upstream.
func TestForwardSkipsQuotaExhaustedFreeChannel(t *testing.T) {
	svc := newFreeChannelGateway(t)
	svc.SetFreeChannelQuotaHook(func(providerID string) bool { return providerID == "cerebras" })
	steps := []routing.PlanStep{{
		Channel:       config.Channel{ChannelID: "free-1", ProviderType: "cerebras", BaseURL: "https://free.example.com", Enabled: true},
		UpstreamModel: "llama-3.3-70b",
	}}
	_, _, attempts, err := svc.forwardRequest(context.Background(), steps, &protocol.CanonicalRequest{}, "")
	if err == nil {
		t.Fatal("expected an error when the only candidate is quota-blocked")
	}
	if len(attempts) != 1 || attempts[0].Status != "free_quota_exhausted" {
		t.Fatalf("expected one free_quota_exhausted attempt, got %+v", attempts)
	}
}
