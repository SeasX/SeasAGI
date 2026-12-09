package gateway

// End-to-end integration test: drive the real handleChatCompletions
// main chain with httptest fake upstream / fake Grant relay (auth -> rate limiting -> DLP -> Caveman injection -> RTK compression -> routing -> forwarding -> response passthrough),
// verifying that Caveman/RTK modifications truly reach the upstream, not just take effect at the unit-test level.

import (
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
)

const (
	integrationAccessToken = "e2e-access-token"
	integrationChannelID   = "chan-e2e"
	integrationComboName   = "e2e-combo"
	integrationModel       = "test-model"

	cavemanConciseMarker = "Be concise. Use fewer words."
	rtkTruncateMarker    = "... (truncated) ..."
)

// wireMessage is used to assert the messages structure that reaches the upstream.
type wireMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type wireChatBody struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
}

// recordingUpstream records received request bodies and returns a fixed OpenAI non-streaming completion.
type recordingUpstream struct {
	mu      sync.Mutex
	bodies  []wireChatBody
	handler http.HandlerFunc
}

func newRecordingUpstream(t *testing.T, path, reply string) (*httptest.Server, *recordingUpstream) {
	t.Helper()
	rec := &recordingUpstream{}
	rec.handler = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		var body wireChatBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
			return
		}
		rec.mu.Lock()
		rec.bodies = append(rec.bodies, body)
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-e2e","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
	}
	srv := httptest.NewServer(rec.handler)
	t.Cleanup(srv.Close)
	return srv, rec
}

func (r *recordingUpstream) last(t *testing.T) wireChatBody {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.bodies) == 0 {
		t.Fatal("upstream received no requests")
	}
	return r.bodies[len(r.bodies)-1]
}

// buildLongGitDiff builds an oversized tool result (about 4KB) that RTK auto-detects as a git-diff.
func buildLongGitDiff() string {
	var sb strings.Builder
	sb.WriteString("diff --git a/internal/app/app.go b/internal/app/app.go\n")
	sb.WriteString("index 1a2b3c4..5d6e7f8 100644\n")
	sb.WriteString("--- a/internal/app/app.go\n")
	sb.WriteString("+++ b/internal/app/app.go\n")
	sb.WriteString("@@ -10,6 +10,40 @@\n")
	for i := 0; i < 60; i++ {
		sb.WriteString(fmt.Sprintf("+\tnewlyAddedLine_%02d := computeValue(%d) // padded padding padding\n", i, i))
	}
	return sb.String()
}

// writeIntegrationConfig pre-writes the config file (NewServiceWithPath loads channels and config from the file),
// registering a channel_type=byok channel pointing at the fake upstream to bypass the macOS Keychain (the custom type reads the real keychain).
func writeIntegrationConfig(t *testing.T, upstreamURL string, extra map[string]any) string {
	t.Helper()
	cfg := map[string]any{
		"default_model":        integrationModel,
		"default_combo_name":   integrationComboName,
		"routing_strategy":     "fallback",
		"rtk_enabled":          true,
		"rtk_max_output_chars": 500,
		"caveman_enabled":      true,
		"caveman_style":        "concise",
		"model_combos": []map[string]any{{
			"name":        integrationComboName,
			"strategy":    "fallback",
			"sticky_uses": 1,
			"steps":       []map[string]any{{"channel_id": integrationChannelID, "model": integrationModel}},
		}},
	}
	for k, v := range extra {
		cfg[k] = v
	}
	state := map[string]any{
		"config": cfg,
		"channels": []map[string]any{{
			"channel_id":    integrationChannelID,
			"channel_type":  "byok",
			"provider_type": "openai",
			"display_name":  "E2E Upstream",
			"base_url":      upstreamURL,
			"enabled":       true,
			"health_status": "healthy",
			"weight":        1,
		}},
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

// newIntegrationGateway builds a real gateway Service from the pre-written config.
func newIntegrationGateway(t *testing.T, configPath string) *Service {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // isolate HOME writes for logs / state store
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, configPath)
	svc := NewService(0, integrationAccessToken, cfgSvc, auth.NewService(), logs.NewService())
	// See newChannelGateway: Stop/logging.Close release the state store and
	// log file handles before TempDir cleanup removes the isolated HOME.
	t.Cleanup(func() {
		svc.Stop()
		_ = logging.Close()
	})
	return svc
}

// postChat calls handleChatCompletions directly with a valid token and returns the recorder.
func postChat(t *testing.T, svc *Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.handleChatCompletions(rec, req)
	return rec
}

func chatRequestBody(toolContent string) string {
	b, _ := json.Marshal(map[string]any{
		"model": integrationModel,
		"messages": []map[string]any{
			{"role": "system", "content": "You are a helpful assistant."},
			{"role": "user", "content": "Summarize the changes."},
			{"role": "tool", "tool_call_id": "call_1", "content": toolContent},
		},
	})
	return string(b)
}

func contentString(t *testing.T, m wireMessage) string {
	t.Helper()
	s, ok := m.Content.(string)
	if !ok {
		t.Fatalf("message %q content is not a string: %T", m.Role, m.Content)
	}
	return s
}

// TestIntegrationBYOKComboAppliesCavemanAndRTK verifies the Combo/BYOK path:
// the Caveman system prompt and RTK compression truly reach the upstream, the response is passed through verbatim, and SetRTKConfig hot reload takes effect immediately.
func TestIntegrationBYOKComboAppliesCavemanAndRTK(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "upstream-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))

	longDiff := buildLongGitDiff()
	resp := postChat(t, svc, chatRequestBody(longDiff))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	// Response direction passes through verbatim: what the client gets is the fake upstream completion
	if !strings.Contains(resp.Body.String(), "upstream-ok") {
		t.Errorf("client response should pass through upstream body, got: %s", resp.Body.String())
	}

	sent := rec.last(t)
	// Caveman: the system prompt injection truly reaches the upstream, and is injected only once (idempotent)
	if len(sent.Messages) == 0 || sent.Messages[0].Role != "system" {
		t.Fatalf("first upstream message should be system, got %+v", sent.Messages)
	}
	sysContent := contentString(t, sent.Messages[0])
	if !strings.Contains(sysContent, cavemanConciseMarker) {
		t.Errorf("caveman prompt should reach upstream, got system content: %q", sysContent)
	}
	if strings.HasPrefix(sysContent, cavemanConciseMarker) {
		t.Errorf("caveman prompt should be appended to original system content, got: %q", sysContent)
	}
	if got := strings.Count(sysContent, cavemanConciseMarker); got != 1 {
		t.Errorf("caveman prompt should appear exactly once, got %d", got)
	}

	// RTK: the oversized tool result is compressed to the 500-char limit (including the truncation marker)
	var toolMsg *wireMessage
	for i := range sent.Messages {
		if sent.Messages[i].Role == "tool" {
			toolMsg = &sent.Messages[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatal("tool message missing from upstream request")
	}
	toolContent := contentString(t, *toolMsg)
	if len(toolContent) >= len(longDiff) {
		t.Errorf("tool result should be compressed: original=%d sent=%d", len(longDiff), len(toolContent))
	}
	if !strings.Contains(toolContent, rtkTruncateMarker) {
		t.Errorf("compressed tool result should contain truncation marker, got:\n%s", toolContent)
	}
	if !strings.HasPrefix(toolContent, "diff --git") {
		t.Errorf("compressed tool result should keep diff header, got:\n%s", toolContent)
	}
	if sent.Model != integrationModel {
		t.Errorf("upstream model = %q, want %q", sent.Model, integrationModel)
	}

	// Hot reload: after disabling RTK, the same entry no longer compresses, but Caveman injection remains
	svc.SetRTKConfig(false, 0)
	resp2 := postChat(t, svc, chatRequestBody(longDiff))
	if resp2.Code != http.StatusOK {
		t.Fatalf("second request status = %d", resp2.Code)
	}
	sent2 := rec.last(t)
	var tool2 *wireMessage
	for i := range sent2.Messages {
		if sent2.Messages[i].Role == "tool" {
			tool2 = &sent2.Messages[i]
			break
		}
	}
	if tool2 == nil {
		t.Fatal("tool message missing after RTK disabled")
	}
	if got := contentString(t, *tool2); got != longDiff {
		t.Errorf("tool result should be untouched after RTK disabled")
	}
	if !strings.Contains(contentString(t, sent2.Messages[0]), cavemanConciseMarker) {
		t.Error("caveman prompt should still reach upstream after RTK disabled")
	}
}

// TestIntegrationGrantRelayCarriesCavemanAndRTK verifies the Grant relay path:
// the request body (bodyBytes) likewise carries the Caveman injection and RTK-compressed messages.
func TestIntegrationGrantRelayCarriesCavemanAndRTK(t *testing.T) {
	relay, rec := newRecordingUpstream(t, "/relay/chat/completions", "relay-ok")
	upstream, _ := newRecordingUpstream(t, "/v1/chat/completions", "upstream-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, map[string]any{
		"selected_grant_id":        "grant-e2e",
		"selected_grant_relay_url": relay.URL,
	}))

	longDiff := buildLongGitDiff()
	resp := postChat(t, svc, chatRequestBody(longDiff))

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), "relay-ok") {
		t.Errorf("client response should pass through relay body, got: %s", resp.Body.String())
	}

	// After a Grant hit, forward the relay response directly; the client already receiving relay-ok means the Grant path was hit.

	sent := rec.last(t)
	if len(sent.Messages) == 0 || sent.Messages[0].Role != "system" {
		t.Fatalf("relay first message should be system, got %+v", sent.Messages)
	}
	if !strings.Contains(contentString(t, sent.Messages[0]), cavemanConciseMarker) {
		t.Errorf("caveman prompt should reach grant relay, got system content: %q", contentString(t, sent.Messages[0]))
	}
	var toolMsg *wireMessage
	for i := range sent.Messages {
		if sent.Messages[i].Role == "tool" {
			toolMsg = &sent.Messages[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatal("tool message missing from relay request")
	}
	toolContent := contentString(t, *toolMsg)
	if len(toolContent) >= len(longDiff) {
		t.Errorf("tool result should be compressed on grant path: original=%d sent=%d", len(longDiff), len(toolContent))
	}
	if !strings.Contains(toolContent, rtkTruncateMarker) {
		t.Errorf("compressed tool result should contain truncation marker on grant path, got:\n%s", toolContent)
	}
}
