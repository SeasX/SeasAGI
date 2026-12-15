package gateway

// Plugin hook wiring, end to end: a real chat request through handleChat
// must fire the lifecycle hooks the built-in plugins hang off, and the
// failover-429 plugin's switch must genuinely gate 429 failover.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/builtins"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

func TestPluginHooksFireOnChatRequest(t *testing.T) {
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "hello")
	path := writeIntegrationConfig(t, upstream.URL, nil)
	svc := newIntegrationGateway(t, path)

	reg := plugin.NewRegistry()
	builtins.RegisterAll(reg, builtins.Deps{Config: svc.configSvc, Usage: usage.NewService()})
	svc.SetPluginRegistry(reg)

	rec := postChat(t, svc, chatRequestBody("short tool output"))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat request failed: %d %s", rec.Code, rec.Body.String())
	}

	var completed, attributed bool
	for _, e := range reg.GetAuditLog() {
		if e.Plugin == plugin.NameRequestAudit && e.Action == "request_completed" {
			completed = true
		}
		if e.Plugin == plugin.NameCostAttribution {
			attributed = true
		}
	}
	if !completed {
		t.Error("request-audit plugin did not record the completed request")
	}
	if !attributed {
		t.Error("cost-attribution plugin did not stamp the completed request")
	}
	// The full 14-event surface should report handlers for the runtime events.
	if got := len(reg.GetHooks(plugin.HookOnRequest)); got == 0 {
		t.Error("onRequest should have handlers")
	}
	if got := len(reg.GetHooks(plugin.HookOnResponse)); got == 0 {
		t.Error("onResponse should have handlers")
	}
}

func TestPluginActiveSemantics(t *testing.T) {
	svc := &Service{}
	if !svc.pluginActive(plugin.NameFailover429) {
		t.Error("no registry: plugin must count as active")
	}
	reg := plugin.NewRegistry()
	svc.SetPluginRegistry(reg)
	if !svc.pluginActive(plugin.NameFailover429) {
		t.Error("unregistered plugin must count as active")
	}
	reg.Register(&plugin.Plugin{Name: plugin.NameFailover429, Enabled: false})
	if svc.pluginActive(plugin.NameFailover429) {
		t.Error("registered+disabled plugin must count as inactive")
	}
	reg.Enable(plugin.NameFailover429)
	if !svc.pluginActive(plugin.NameFailover429) {
		t.Error("registered+enabled plugin must count as active")
	}
}

// writeTwoChannelConfig builds a combo whose first step hits a 429-only
// upstream and whose second step hits a healthy one.
func writeTwoChannelConfig(t *testing.T, urlA, urlB string) string {
	t.Helper()
	state := map[string]any{
		"config": map[string]any{
			"default_model":      integrationModel,
			"default_combo_name": integrationComboName,
			"routing_strategy":   "fallback",
			// Isolate the failover gate: no penalty demotion, no session
			// reordering, no cooldown — otherwise a penalized/sticky
			// channel A would silently stop being tried first.
			"optimizations": map[string]any{
				"mode": "value_first", "penalty_enabled": false, "sticky_enabled": false,
				"health_check_enabled": false, "cooldown_enabled": false, "preset_enabled": false,
			},
			"model_combos": []map[string]any{{
				"name":        integrationComboName,
				"strategy":    "fallback",
				"sticky_uses": 100,
				"steps": []map[string]any{
					{"channel_id": "chan-a", "model": integrationModel},
					{"channel_id": "chan-b", "model": integrationModel},
				},
			}},
		},
		"channels": []map[string]any{
			{"channel_id": "chan-a", "channel_type": "byok", "provider_type": "openai", "display_name": "A 429", "base_url": urlA, "enabled": true, "health_status": "healthy", "weight": 1},
			{"channel_id": "chan-b", "channel_type": "byok", "provider_type": "openai", "display_name": "B OK", "base_url": urlB, "enabled": true, "health_status": "healthy", "weight": 1},
		},
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFailover429PluginGatesFailover(t *testing.T) {
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"rate limited","type":"rate_limit_error"}}`)
	}))
	t.Cleanup(srvA.Close)
	srvB, _ := newRecordingUpstream(t, "/v1/chat/completions", "from-b")

	path := writeTwoChannelConfig(t, srvA.URL, srvB.URL)
	svc := newIntegrationGateway(t, path)
	reg := plugin.NewRegistry()
	builtins.RegisterAll(reg, builtins.Deps{Config: svc.configSvc, Usage: usage.NewService()})
	svc.SetPluginRegistry(reg)

	// Failover on (default): the 429 from A fails over to B.
	if rec := postChat(t, svc, chatRequestBody("short tool output")); rec.Code != http.StatusOK {
		t.Fatalf("with failover-429 enabled, expected 200 via channel B, got %d: %s", rec.Code, rec.Body.String())
	}

	// Failover off: the 429 is surfaced, B is never tried. A different
	// user message means a different session, so session stickiness
	// (which would pin this session to B after the first request) does
	// not mask the gate.
	reg.Disable(plugin.NameFailover429)
	other, _ := json.Marshal(map[string]any{
		"model": integrationModel,
		"messages": []map[string]any{
			{"role": "user", "content": "A completely different question."},
		},
	})
	if rec := postChat(t, svc, string(other)); rec.Code == http.StatusOK {
		t.Fatalf("with failover-429 disabled, expected the 429 to surface, got 200: %s", rec.Body.String())
	}
}
