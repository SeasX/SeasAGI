package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAgentResilienceDefaultsAreDisabled(t *testing.T) {
	svc := NewServiceWithPath(AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
	cfg := svc.GetAgentResilience()
	if cfg.Enabled || cfg.HoldEnabled() || cfg.ChannelFailoverEnabled() {
		t.Fatalf("resilience must be off by default: %+v", cfg)
	}
	if cfg.MaxWaitSec != DefaultAgentResilienceMaxWaitSec ||
		cfg.RetryIntervalMs != DefaultAgentResilienceRetryIntervalMs ||
		cfg.MaxRetryIntervalMs != DefaultAgentResilienceMaxRetryIntervalMs {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestAgentResilienceEnabledImpliesHoldAndFailover(t *testing.T) {
	cfg := AgentResilienceConfig{Enabled: true}.Normalized()
	if !cfg.HoldEnabled() || !cfg.ChannelFailoverEnabled() {
		t.Fatalf("enabling the mode turns on hold and channel failover by default: %+v", cfg)
	}
	off := false
	cfg = AgentResilienceConfig{Enabled: true, HoldOnAllFailed: &off, FailoverOnChannelErrors: &off}.Normalized()
	if cfg.HoldEnabled() || cfg.ChannelFailoverEnabled() {
		t.Fatalf("explicit opt-outs must be honored: %+v", cfg)
	}
}

func TestAgentResilienceNormalizeClamps(t *testing.T) {
	cfg := AgentResilienceConfig{
		Enabled:            true,
		MaxWaitSec:         99999,
		RetryIntervalMs:    1,
		MaxRetryIntervalMs: 999999,
	}.Normalized()
	if cfg.MaxWaitSec != MaxAgentResilienceMaxWaitSec {
		t.Fatalf("MaxWaitSec = %d, want clamp to %d", cfg.MaxWaitSec, MaxAgentResilienceMaxWaitSec)
	}
	if cfg.RetryIntervalMs != MinAgentResilienceRetryIntervalMs {
		t.Fatalf("RetryIntervalMs = %d, want clamp to %d", cfg.RetryIntervalMs, MinAgentResilienceRetryIntervalMs)
	}
	if cfg.MaxRetryIntervalMs != MaxAgentResilienceMaxRetryIntervalMs {
		t.Fatalf("MaxRetryIntervalMs = %d, want clamp to %d", cfg.MaxRetryIntervalMs, MaxAgentResilienceMaxRetryIntervalMs)
	}
	cfg = AgentResilienceConfig{RetryIntervalMs: 8000, MaxRetryIntervalMs: 2000}.Normalized()
	if cfg.RetryIntervalMs != 2000 {
		t.Fatalf("initial interval must not exceed the max interval: %+v", cfg)
	}
}

func TestAgentResiliencePersistsAndLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	svc := NewServiceWithPath(AppConfig{}, path)
	off := false
	if err := svc.SetAgentResilience(AgentResilienceConfig{Enabled: true, MaxWaitSec: 30, HoldOnAllFailed: &off}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk struct {
		Config struct {
			AgentResilience map[string]any `json:"agent_resilience"`
		} `json:"config"`
	}
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Config.AgentResilience["enabled"] != true || onDisk.Config.AgentResilience["max_wait_sec"] != float64(30) {
		t.Fatalf("agent_resilience not persisted under its JSON key: %s", raw)
	}

	reloaded := NewServiceWithPath(AppConfig{}, path).GetAgentResilience()
	if !reloaded.Enabled || reloaded.MaxWaitSec != 30 || reloaded.HoldEnabled() || !reloaded.ChannelFailoverEnabled() {
		t.Fatalf("reloaded config mismatch: %+v", reloaded)
	}
}
