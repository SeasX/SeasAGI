package providers

// PX-16 iteration 17 (2026-12-20): Gemini Code Assist and
// Antigravity subscription calls ride the v1internal envelope on
// the Code Assist host. These tests pin both envelope flavors, the
// streaming unwrap, and the personal-account (Google One) Bearer
// behaviour on the standard endpoint.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type capturedCloudCodeCall struct {
	Path     string
	Headers  http.Header
	Envelope map[string]any
}

func cloudCodeTestServer(t *testing.T, stream bool, captured *capturedCloudCodeCall) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.Path = r.URL.Path
		captured.Headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &captured.Envelope); err != nil {
			t.Errorf("decode envelope: %v", err)
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Hel\"}],\"role\":\"model\"}}]}}\n\n"))
			_, _ = w.Write([]byte("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"lo\"}],\"role\":\"model\"},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":4,\"candidatesTokenCount\":2}}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"candidates":[{"content":{"parts":[{"text":"hello"}],"role":"model"},"finishReason":"STOP"}],` +
			`"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":1}}}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func withCloudCodeBase(t *testing.T, url string) {
	t.Helper()
	old := cloudCodeBaseURL
	cloudCodeBaseURL = url
	t.Cleanup(func() { cloudCodeBaseURL = old })
}

func TestCloudCodeGeminiFlavorEnvelope(t *testing.T) {
	var captured capturedCloudCodeCall
	server := cloudCodeTestServer(t, false, &captured)
	withCloudCodeBase(t, server.URL)

	config := &ProviderConfig{
		ProviderType:   "gemini",
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			CodeAssistProjectConfigKey: "proj-123",
		},
	}
	resp, err := cloudCodeChatCompletions(context.Background(), config, &UpstreamRequest{
		Model:    "gemini-2.5-pro",
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("cloudCodeChatCompletions failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"hello"`) {
		t.Fatalf("translated body = %s, want the unwrapped hello text", body)
	}

	if captured.Path != "/v1internal:generateContent" {
		t.Fatalf("path = %q, want /v1internal:generateContent", captured.Path)
	}
	if captured.Envelope["project"] != "proj-123" || captured.Envelope["model"] != "gemini-2.5-pro" {
		t.Fatalf("envelope head = %v, want project + model", captured.Envelope)
	}
	if _, has := captured.Envelope["request"]; !has {
		t.Fatalf("envelope missing the inner request: %v", captured.Envelope)
	}
	if _, has := captured.Envelope["requestId"]; has {
		t.Fatalf("Gemini flavor must not carry Antigravity fields: %v", captured.Envelope)
	}
	if got := captured.Headers.Get("Authorization"); got != "Bearer oauth-access-token" {
		t.Fatalf("Authorization = %q, want the OAuth bearer token", got)
	}
	if got := captured.Headers.Get("x-goog-api-key"); got != "" {
		t.Fatalf("x-goog-api-key must not be sent, got %q", got)
	}
	if ua := captured.Headers.Get("User-Agent"); !strings.HasPrefix(ua, "GeminiCLI/") {
		t.Fatalf("User-Agent = %q, want the GeminiCLI shape", ua)
	}
}

func TestCloudCodeAntigravityFlavorEnvelope(t *testing.T) {
	var captured capturedCloudCodeCall
	server := cloudCodeTestServer(t, false, &captured)
	withCloudCodeBase(t, server.URL)

	config := &ProviderConfig{
		ProviderType:   "openai",
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			AntigravityProjectConfigKey: "ag-proj",
		},
	}
	resp, err := (&OpenAIExecutor{}).ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model:    "gemini-2.5-pro",
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("OpenAIExecutor dispatch failed: %v", err)
	}
	defer resp.Body.Close()

	if captured.Envelope["project"] != "ag-proj" {
		t.Fatalf("envelope project = %v, want ag-proj", captured.Envelope["project"])
	}
	if captured.Envelope["userAgent"] != "antigravity" || captured.Envelope["requestType"] != "agent" {
		t.Fatalf("Antigravity envelope fields wrong: %v", captured.Envelope)
	}
	if rid, _ := captured.Envelope["requestId"].(string); !strings.HasPrefix(rid, "agent-") {
		t.Fatalf("requestId = %q, want the agent- prefix", rid)
	}
	if ua := captured.Headers.Get("User-Agent"); !strings.HasPrefix(ua, "antigravity/hub/") {
		t.Fatalf("User-Agent = %q, want the Antigravity Hub shape", ua)
	}
}

func TestCloudCodeStreamingUnwrap(t *testing.T) {
	var captured capturedCloudCodeCall
	server := cloudCodeTestServer(t, true, &captured)
	withCloudCodeBase(t, server.URL)

	config := &ProviderConfig{
		ProviderType:   "gemini",
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			CodeAssistProjectConfigKey: "proj-123",
		},
	}
	resp, err := cloudCodeChatCompletions(context.Background(), config, &UpstreamRequest{
		Model:    "gemini-2.5-pro",
		Stream:   true,
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("streaming call failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	if !strings.Contains(text, "Hel") || !strings.Contains(text, "lo") {
		t.Fatalf("stream = %s, want both text deltas", text)
	}
	if captured.Path != "/v1internal:streamGenerateContent" {
		t.Fatalf("path = %q, want the streaming action", captured.Path)
	}
}

func TestCloudCodeDetectionBoundaries(t *testing.T) {
	base := &ProviderConfig{
		ProviderType:   "gemini",
		APIKey:         "k",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			CodeAssistProjectConfigKey: "proj-123",
		},
	}
	if !isCloudCodeSubscriptionChannel(base) {
		t.Fatal("project-carrying OAuth channel must be detected")
	}

	apiKeyMode := *base
	apiKeyMode.CredentialMode = CredentialModeAPIKey
	if isCloudCodeSubscriptionChannel(&apiKeyMode) {
		t.Fatal("API-key mode must never be detected as a subscription channel")
	}

	personal := &ProviderConfig{
		ProviderType:   "gemini",
		APIKey:         "k",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			SubscriptionVendorConfigKey: SubscriptionVendorGemini,
		},
	}
	if isCloudCodeSubscriptionChannel(personal) {
		t.Fatal("a personal account without a project must stay on the standard endpoint")
	}
}

func TestGeminiPersonalAccountUsesBearerOnStandardEndpoint(t *testing.T) {
	var gotPath, gotAuth, gotAPIKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("x-goog-api-key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`))
	}))
	defer server.Close()

	config := &ProviderConfig{
		ProviderType:   "gemini",
		BaseURL:        server.URL,
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			SubscriptionVendorConfigKey: SubscriptionVendorGemini,
		},
	}
	resp, err := (&GeminiExecutor{}).ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model:    "gemini-2.5-flash",
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("personal-account call failed: %v", err)
	}
	defer resp.Body.Close()

	if !strings.HasPrefix(gotPath, "/v1/models/gemini-2.5-flash:generateContent") {
		t.Fatalf("path = %q, want the standard endpoint", gotPath)
	}
	if gotAuth != "Bearer oauth-access-token" {
		t.Fatalf("Authorization = %q, want Bearer", gotAuth)
	}
	if gotAPIKey != "" {
		t.Fatalf("x-goog-api-key must not carry an OAuth token, got %q", gotAPIKey)
	}
}
