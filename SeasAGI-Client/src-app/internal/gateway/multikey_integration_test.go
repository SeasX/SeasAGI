package gateway

// End-to-end integration test (multi-account fault tolerance + streaming accounting): drives the real gateway main chain to verify P0/P1 fixes
// take effect on the full chain, not just at the unit level.
//
// Note: the multi-key rotation/cooldown cases drive forwardRequest (the production forwarding function) directly, with candidate steps constructed
// in memory to avoid writing to the system keychain on macOS (loading plaintext multi-key config migrates into keychain,
// making tests depend on external state and slow); the streaming accounting case drives the full handleChatCompletions entry.

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// writeMultiKeyConfig pre-writes the config: a single channel (byok); writes api_keys when keys is non-empty.
func writeMultiKeyConfig(t *testing.T, upstreamURL string, keys []string, extraCfg map[string]any) string {
	t.Helper()
	cfg := map[string]any{
		"default_model":      integrationModel,
		"default_combo_name": integrationComboName,
		"routing_strategy":   "fallback",
		"rtk_enabled":        false,
		"caveman_enabled":    false,
		"model_combos": []map[string]any{{
			"name":        integrationComboName,
			"strategy":    "fallback",
			"sticky_uses": 1,
			"steps":       []map[string]any{{"channel_id": integrationChannelID, "model": integrationModel}},
		}},
	}
	for k, v := range extraCfg {
		cfg[k] = v
	}
	channel := map[string]any{
		"channel_id":    integrationChannelID,
		"channel_type":  "byok",
		"provider_type": "openai",
		"display_name":  "E2E MultiKey",
		"base_url":      upstreamURL,
		"enabled":       true,
		"health_status": "healthy",
		"weight":        1,
	}
	if len(keys) > 0 {
		channel["api_keys"] = keys
	}
	state := map[string]any{"config": cfg, "channels": []map[string]any{channel}}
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

// newForwardTestService builds a gateway Service under an isolated HOME (no channel config, does not touch keychain).
func newForwardTestService(t *testing.T) *Service {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
	svc := NewService(0, integrationAccessToken, cfgSvc, auth.NewService(), logs.NewService())
	// See newChannelGateway: Stop/logging.Close release the state store and
	// log file handles before TempDir cleanup removes the isolated HOME.
	t.Cleanup(func() {
		svc.Stop()
		_ = logging.Close()
	})
	return svc
}

// keyedUpstream records the hit count for each key; only "good-key" returns 200, others return 401.
type keyedUpstream struct {
	mu   sync.Mutex
	seen map[string]int
}

func newKeyedUpstream(t *testing.T) (*httptest.Server, *keyedUpstream) {
	t.Helper()
	u := &keyedUpstream{seen: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		u.mu.Lock()
		u.seen[key]++
		u.mu.Unlock()

		if key != "good-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-mk","object":"chat.completion","model":"%s","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, integrationModel)
	}))
	t.Cleanup(srv.Close)
	return srv, u
}

func (u *keyedUpstream) count(key string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen[key]
}

func multiKeySteps(upstreamURL string) []routing.PlanStep {
	return []routing.PlanStep{{
		Channel: config.Channel{
			ChannelID:    "chan-mk",
			ChannelType:  "byok",
			ProviderType: "openai",
			BaseURL:      upstreamURL,
			Enabled:      true,
			HealthStatus: "healthy",
			APIKeys:      []string{"bad-key", "good-key"},
		},
		UpstreamModel: integrationModel,
		StepRole:      "primary",
	}}
}

// TestMultiKeyRotationAndCooldown verifies: a bad key (401) triggers per-key cooldown and is skipped, and a healthy key takes over;
// subsequent requests no longer waste attempts on the cooled-down bad key (before the fix this failed due to SetKeys reset + whole-channel skip).
func TestMultiKeyRotationAndCooldown(t *testing.T) {
	upstream, rec := newKeyedUpstream(t)
	svc := newForwardTestService(t)
	steps := multiKeySteps(upstream.URL)
	req := &protocol.CanonicalRequest{
		Model:    integrationModel,
		Messages: []map[string]any{{"role": "user", "content": "hello"}},
	}

	resp, _, _, err := svc.forwardRequest(context.Background(), steps, req, "sess-1")
	if err != nil {
		t.Fatalf("first forward: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first status = %d, want 200", resp.StatusCode)
	}
	if rec.count("bad-key") != 1 {
		t.Fatalf("bad-key attempts = %d, want 1", rec.count("bad-key"))
	}
	if rec.count("good-key") != 1 {
		t.Fatalf("good-key attempts = %d, want 1", rec.count("good-key"))
	}
	if !svc.cooldownMgr.IsOnCooldown("bad-key") {
		t.Fatal("bad-key should be put on cooldown after 401")
	}

	// Second time: the bad key is on cooldown -> skipped, only the good key hits the upstream
	resp2, _, _, err := svc.forwardRequest(context.Background(), steps, req, "sess-2")
	if err != nil {
		t.Fatalf("second forward: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, want 200", resp2.StatusCode)
	}
	if rec.count("bad-key") != 1 {
		t.Fatalf("bad-key should be skipped on cooldown, attempts = %d", rec.count("bad-key"))
	}
	if rec.count("good-key") != 2 {
		t.Fatalf("good-key attempts = %d, want 2", rec.count("good-key"))
	}
}

func simpleChatBody(stream bool) string {
	b, _ := json.Marshal(map[string]any{
		"model":    integrationModel,
		"messages": []map[string]any{{"role": "user", "content": "hello"}},
		"stream":   stream,
	})
	return string(b)
}

// TestStreamingResponseAccounting verifies that streaming responses (SSE) still correctly capture and account tokens after passing through the full main chain.
func TestStreamingResponseAccounting(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		writeSSE := func(line string) {
			_, _ = fmt.Fprintln(w, line)
			_, _ = fmt.Fprintln(w)
			if flusher != nil {
				flusher.Flush()
			}
		}
		writeSSE(`data: {"id":"x","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"}}]}`)
		writeSSE(`data: {"id":"x","object":"chat.completion.chunk","usage":{"prompt_tokens":100,"completion_tokens":20}}`)
		writeSSE(`data: [DONE]`)
	}))
	defer upstream.Close()

	// newIntegrationGateway isolates HOME to a temp dir, and the usage service is then created under this HOME.
	svc := newIntegrationGateway(t, writeMultiKeyConfig(t, upstream.URL, nil, nil))
	usageSvc := usage.NewService()
	svc.SetUsageService(usageSvc)

	resp := postChat(t, svc, simpleChatBody(true))
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), "[DONE]") {
		t.Fatalf("streamed body should pass through, got: %s", resp.Body.String())
	}

	records := usageSvc.GetAllRecords()
	if len(records) != 1 {
		t.Fatalf("expected 1 usage record, got %d", len(records))
	}
	r := records[0]
	if r.InputTokens != 100 || r.OutputTokens != 20 {
		t.Fatalf("streamed tokens = (in=%d out=%d), want (100, 20)", r.InputTokens, r.OutputTokens)
	}
}
