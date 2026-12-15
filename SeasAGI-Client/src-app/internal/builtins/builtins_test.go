package builtins

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

func testDeps(t *testing.T, cfg config.AppConfig) (Deps, *config.Service) {
	t.Helper()
	// Isolated path per test: the config service persists on save, so a
	// shared path would let one test's saved config load over the next
	// test's fixture. With a fresh dir, load() finds nothing and the
	// passed config stays authoritative.
	svc := config.NewServiceWithPath(cfg, filepath.Join(t.TempDir(), "config.json"))
	return Deps{Config: svc, Usage: usage.NewService()}, svc
}

func TestRegisterAllDefaults(t *testing.T) {
	deps, _ := testDeps(t, config.AppConfig{})
	reg := plugin.NewRegistry()
	RegisterAll(reg, deps)

	if got := len(reg.ListPlugins()); got != 11 {
		t.Fatalf("expected 11 built-in plugins, got %d", got)
	}
	for _, name := range []string{plugin.NameRequestAudit, plugin.NameRedactGuard, plugin.NameRateLimit,
		plugin.NameFailover429, plugin.NameQuotaWatch, plugin.NameCostAttribution, plugin.NameSessionSticky} {
		if !reg.IsEnabled(name) {
			t.Errorf("%s should default to enabled", name)
		}
	}
	for _, name := range []string{plugin.NameContextCompact, plugin.NameOutputTrim, plugin.NameBudgetGuard, plugin.NameWebhookNotify} {
		if reg.IsEnabled(name) {
			t.Errorf("%s should default to disabled", name)
		}
	}
	// Hook surface: onRequest carries redact-guard (budget-guard is disabled by default).
	events := reg.GetActiveEvents()
	found := false
	for _, e := range events {
		if e == plugin.HookOnRequest {
			found = true
		}
	}
	if !found {
		t.Error("onRequest should have active handlers after RegisterAll")
	}
}

func TestRegisterAllRespectsPersistedOverrides(t *testing.T) {
	deps, _ := testDeps(t, config.AppConfig{
		PluginEnabled: map[string]bool{plugin.NameRequestAudit: false, plugin.NameBudgetGuard: true},
		RTKEnabled:    true,
	})
	reg := plugin.NewRegistry()
	RegisterAll(reg, deps)
	if reg.IsEnabled(plugin.NameRequestAudit) {
		t.Error("persisted override should disable request-audit")
	}
	if !reg.IsEnabled(plugin.NameBudgetGuard) {
		t.Error("persisted override should enable budget-guard")
	}
	if !reg.IsEnabled(plugin.NameContextCompact) {
		t.Error("RTKEnabled=true should enable context-compact when no override exists")
	}
}

func TestRedactGuardDetectsSecret(t *testing.T) {
	deps, _ := testDeps(t, config.AppConfig{})
	reg := plugin.NewRegistry()
	RegisterAll(reg, deps)

	ctx := &plugin.PluginContext{
		Body:     map[string]any{"messages": []any{map[string]any{"role": "user", "content": "my key is sk-1234567890abcdefghijklmnop"}}},
		Metadata: map[string]interface{}{},
	}
	reg.RunOnRequest(ctx)
	if ctx.Metadata["redact_guard"] != "secret_detected" {
		t.Fatalf("expected redact_guard metadata, got %v", ctx.Metadata)
	}
	found := false
	for _, e := range reg.GetAuditLog() {
		if e.Plugin == plugin.NameRedactGuard && e.Action == "secret_detected_in_request" {
			found = true
		}
		if strings.Contains(e.Action, "sk-1234") {
			t.Fatal("audit log must never contain the secret value")
		}
	}
	if !found {
		t.Error("expected a secret_detected_in_request audit entry")
	}
}

func TestBudgetGuardWarnAndBlock(t *testing.T) {
	cfg := config.AppConfig{PluginEnabled: map[string]bool{plugin.NameBudgetGuard: true}}
	cfg.RateLimit = &config.RateLimitConfig{MonthlyCostLimitUSD: 0.01}
	deps, svc := testDeps(t, cfg)
	// Record enough priced usage to exceed the tiny limit.
	deps.Usage.RecordUsage("ch", "Channel", "gpt-4o", 100000, 100000)
	if got := deps.Usage.GetUsageSummary().MonthCostUSD; got < 0.01 {
		t.Fatalf("test setup: month cost %v did not reach the 0.01 limit", got)
	}
	reg := plugin.NewRegistry()
	RegisterAll(reg, deps)

	// Warn mode: request passes, audit entry written.
	if res := reg.RunOnRequest(&plugin.PluginContext{Metadata: map[string]interface{}{}}); res != nil && res.Blocked {
		t.Fatal("warn mode must not block")
	}
	// Block mode: request is blocked with the budget error payload.
	if err := svc.SetBudgetGuardBlock(true); err != nil {
		t.Fatal(err)
	}
	res := reg.RunOnRequest(&plugin.PluginContext{Metadata: map[string]interface{}{}})
	if res == nil || !res.Blocked {
		t.Fatal("block mode must block once the monthly limit is reached")
	}
}

func TestWebhookNotifyPosts(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "request_failed") {
			hits.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := config.AppConfig{
		PluginEnabled:    map[string]bool{plugin.NameWebhookNotify: true},
		WebhookNotifyURL: srv.URL,
	}
	deps, _ := testDeps(t, cfg)
	reg := plugin.NewRegistry()
	RegisterAll(reg, deps)
	reg.RunOnError(&plugin.PluginContext{Model: "gpt-x", Provider: "openai"})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hits.Load() == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("webhook was not posted")
}
