package providers

// PX-16 iteration 15 (2026-12-20): Claude subscription (OAuth)
// requests must carry the Claude Code wire identity, or Anthropic
// bills them as third-party extra usage. These tests pin the header
// set and the system-block shape for OAuth mode, and the unchanged
// API-key behaviour as a control.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type capturedAnthropicCall struct {
	Headers http.Header
	Body    map[string]any
}

func runAnthropicCall(t *testing.T, config *ProviderConfig, req *UpstreamRequest) capturedAnthropicCall {
	t.Helper()
	var captured capturedAnthropicCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.Headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &captured.Body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5",` +
			`"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn",` +
			`"usage":{"input_tokens":3,"output_tokens":1}}`))
	}))
	defer server.Close()

	config.BaseURL = server.URL
	executor := &AnthropicExecutor{}
	resp, err := executor.ChatCompletions(context.Background(), config, req)
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Status)
	}
	return captured
}

func TestAnthropicOAuthModeSendsClaudeCodeIdentity(t *testing.T) {
	captured := runAnthropicCall(t,
		&ProviderConfig{ProviderType: "anthropic", APIKey: "oauth-access-token", CredentialMode: CredentialModeOAuth},
		&UpstreamRequest{
			Model: "claude-sonnet-4-5",
			Messages: []map[string]any{
				{"role": "system", "content": "Be terse."},
				{"role": "user", "content": "hi"},
			},
		})

	if got := captured.Headers.Get("x-api-key"); got != "" {
		t.Fatalf("OAuth mode must not send x-api-key, got %q", got)
	}
	if got := captured.Headers.Get("Authorization"); got != "Bearer oauth-access-token" {
		t.Fatalf("Authorization = %q, want the OAuth bearer token", got)
	}
	beta := captured.Headers.Get("anthropic-beta")
	for _, want := range []string{"claude-code-20250219", "oauth-2025-04-20", "interleaved-thinking-2025-05-14"} {
		if !strings.Contains(beta, want) {
			t.Fatalf("anthropic-beta %q missing %q", beta, want)
		}
	}
	if strings.Contains(beta, "fine-grained-tool-streaming") {
		t.Fatalf("no-tools request must not carry the tool-streaming beta: %q", beta)
	}
	if ua := captured.Headers.Get("User-Agent"); !strings.HasPrefix(ua, "claude-cli/") {
		t.Fatalf("User-Agent = %q, want the claude-cli shape", ua)
	}
	if got := captured.Headers.Get("x-app"); got != "cli" {
		t.Fatalf("x-app = %q, want cli", got)
	}

	system, ok := captured.Body["system"].([]any)
	if !ok || len(system) != 2 {
		t.Fatalf("system = %v, want a two-block array", captured.Body["system"])
	}
	first, _ := system[0].(map[string]any)
	if first["text"] != claudeCodeIdentityPrompt {
		t.Fatalf("first system block = %v, want the Claude Code identity", first["text"])
	}
	second, _ := system[1].(map[string]any)
	if second["text"] != "Be terse." {
		t.Fatalf("second system block = %v, want the caller's system prompt", second["text"])
	}
}

func TestAnthropicOAuthModeWithToolsUsesFullBetaSet(t *testing.T) {
	captured := runAnthropicCall(t,
		&ProviderConfig{ProviderType: "anthropic", APIKey: "oauth-access-token", CredentialMode: CredentialModeOAuth},
		&UpstreamRequest{
			Model:    "claude-sonnet-4-5",
			Messages: []map[string]any{{"role": "user", "content": "hi"}},
			Extra: map[string]any{
				"tools": []any{map[string]any{
					"type": "function",
					"function": map[string]any{
						"name":        "lookup",
						"description": "look something up",
						"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
					},
				}},
			},
		})

	if beta := captured.Headers.Get("anthropic-beta"); !strings.Contains(beta, "fine-grained-tool-streaming-2025-05-14") {
		t.Fatalf("tool request must carry the full beta set, got %q", beta)
	}
	system, ok := captured.Body["system"].([]any)
	if !ok || len(system) != 1 {
		t.Fatalf("system = %v, want the identity block only", captured.Body["system"])
	}
}

func TestAnthropicAPIKeyModeUnchanged(t *testing.T) {
	captured := runAnthropicCall(t,
		&ProviderConfig{ProviderType: "anthropic", APIKey: "sk-ant-key", CredentialMode: CredentialModeAPIKey},
		&UpstreamRequest{
			Model: "claude-sonnet-4-5",
			Messages: []map[string]any{
				{"role": "system", "content": "Be terse."},
				{"role": "user", "content": "hi"},
			},
		})

	if got := captured.Headers.Get("x-api-key"); got != "sk-ant-key" {
		t.Fatalf("API-key mode must send x-api-key, got %q", got)
	}
	if got := captured.Headers.Get("anthropic-beta"); got != "" {
		t.Fatalf("API-key mode must not force the OAuth beta set, got %q", got)
	}
	if system, ok := captured.Body["system"].(string); !ok || system != "Be terse." {
		t.Fatalf("system = %v, want the plain string prompt", captured.Body["system"])
	}
}

func TestAnthropicOAuthSystemExtraCannotOverwriteIdentity(t *testing.T) {
	// A stray top-level "system" extra must not replace the
	// executor-derived system blocks (identity first in OAuth
	// mode).
	captured := runAnthropicCall(t,
		&ProviderConfig{ProviderType: "anthropic", APIKey: "oauth-access", CredentialMode: CredentialModeOAuth},
		&UpstreamRequest{
			Model: "claude-sonnet-4-5",
			Messages: []map[string]any{
				{"role": "user", "content": "hi"},
			},
			Extra: map[string]any{"system": "rogue system prompt"},
		})
	blocks, ok := captured.Body["system"].([]any)
	if !ok || len(blocks) == 0 {
		t.Fatalf("system = %v, want the derived block array", captured.Body["system"])
	}
	first, _ := blocks[0].(map[string]any)
	if first["text"] != claudeCodeIdentityPrompt {
		t.Fatalf("system[0] = %v, want the Claude Code identity block", first)
	}
}
