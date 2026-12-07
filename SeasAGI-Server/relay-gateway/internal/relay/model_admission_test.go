package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
)

const aliasCatalogYAML = `
version: 2
routes:
  - alias: "chat-fast"
    display_name: "Fast chat"
    input_modalities: ["text"]
    supported_parameters: ["temperature"]
    targets:
      - model: "gpt-4o-mini"
models:
  - name: "gpt-4o-mini"
    display_name: "GPT-4o mini"
    provider: "openai"
    context_window: 128000
    capabilities: ["chat"]
    supported_parameters: ["temperature", "tools"]
    input_modalities: ["text", "image"]
    pricing:
      input_micro_per_1m: 150000
      output_micro_per_1m: 600000
    endpoints: ["chat/completions"]
    updated_at: "2026-11-18"
`

// aliasTestStore builds a channel with an alias layer that only serves the target model gpt-4o-mini.
func aliasTestStore(t *testing.T, upstreamURL string) *channel.Store {
	t.Helper()
	store := newTestStore(t)
	store.AddChannel(channel.Channel{
		ChannelID: "chan_alias",
		BaseURL:   upstreamURL,
		APIKey:    "sk-channel",
		Enabled:   true,
		Models:    []string{"gpt-4o-mini"},
		Health:    channel.HealthStatus{Healthy: true},
	})
	routes, err := channel.ParseCatalogRoutes([]byte(aliasCatalogYAML))
	if err != nil {
		t.Fatalf("parse catalog routes: %v", err)
	}
	store.SetRoutes(routes)
	return store
}

// P2-2: when a client calls an outward alias, the upstream must receive the target inventory model name.
func TestChatCompletionsAliasRewritesToTargetModel(t *testing.T) {
	var gotModel atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var probe struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &probe)
		gotModel.Store(probe.Model)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(upstream.Close)

	useChannelStore(t, aliasTestStore(t, upstream.URL))

	c, rec := newTestContext("POST", "/v1/chat/completions", strings.NewReader(`{"model":"chat-fast","messages":[]}`))
	c.Set("trace_id", "trace-alias")
	ChatCompletions(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got, _ := gotModel.Load().(string); got != "gpt-4o-mini" {
		t.Fatalf("upstream should receive target model, got %q", got)
	}
}

// P2-2: the alias declares text-only input, so a request carrying an image is rejected before forwarding.
func TestChatCompletionsAliasAdmissionRejectsImage(t *testing.T) {
	var calls int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	useChannelStore(t, aliasTestStore(t, upstream.URL))

	body := `{"model":"chat-fast","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`
	c, rec := newTestContext("POST", "/v1/chat/completions", strings.NewReader(body))
	c.Set("trace_id", "trace-alias-image")
	ChatCompletions(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Code  string `json:"code"`
		Field string `json:"field"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error payload: %v", err)
	}
	if payload.Code != "model_capability_unsupported" || payload.Field != "input modality" {
		t.Fatalf("unexpected rejection payload: %+v", payload)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("admission rejection must not reach upstream")
	}
}

// P2-2: /v1/models exposes routable explicit aliases to clients.
func TestListModelsIncludesRouteAliases(t *testing.T) {
	store := newTestStore(t)
	store.AddChannel(channel.Channel{
		ChannelID: "chan_alias",
		BaseURL:   "http://127.0.0.1:1",
		Enabled:   true,
		Models:    []string{"gpt-4o-mini"},
		Health:    channel.HealthStatus{Healthy: true},
	})
	routes, err := channel.ParseCatalogRoutes([]byte(aliasCatalogYAML))
	if err != nil {
		t.Fatalf("parse catalog routes: %v", err)
	}
	store.SetRoutes(routes)
	useChannelStore(t, store)

	c, rec := newTestContext(http.MethodGet, "/v1/models", nil)
	ListModels(c)

	var payload struct {
		Data []struct {
			ID           string `json:"id"`
			SeasAGIRoute bool   `json:"seasagi_route"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode models: %v", err)
	}
	found := false
	for _, m := range payload.Data {
		if m.ID == "chat-fast" && m.SeasAGIRoute {
			found = true
		}
	}
	if !found {
		t.Fatalf("route alias not listed in /v1/models: %s", rec.Body.String())
	}
}
