package providers

// PX-16 iteration 16 (2026-12-20): Codex subscription (OAuth)
// requests must go to the ChatGPT backend in Responses format with
// the Codex CLI identity headers, and the forced-stream reply must
// come back as chat-completions chunks (or one aggregated
// completion). Plain API-key OpenAI channels are pinned unchanged
// as the control, mirroring the iteration 15 Claude tests.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const codexSSEFixture = `event: response.created
data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5-codex","status":"in_progress"}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","output_index":0,"delta":"Hel"}

event: response.output_text.delta
data: {"type":"response.output_text.delta","output_index":0,"delta":"lo"}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"call_9","name":"lookup","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":"}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"\"x\"}"}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello"}]},{"type":"function_call","call_id":"call_9","name":"lookup","arguments":"{\"q\":\"x\"}"}],"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}}}

`

type capturedCodexCall struct {
	Path    string
	Headers http.Header
	Body    map[string]any
}

func runCodexCall(t *testing.T, config *ProviderConfig, req *UpstreamRequest) (capturedCodexCall, string) {
	t.Helper()
	var captured capturedCodexCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.Path = r.URL.Path
		captured.Headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &captured.Body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(codexSSEFixture))
	}))
	defer server.Close()

	config.BaseURL = server.URL
	executor := &OpenAIExecutor{}
	resp, err := executor.ChatCompletions(context.Background(), config, req)
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return captured, string(raw)
}

func codexOAuthConfig() *ProviderConfig {
	return &ProviderConfig{
		ProviderType:   "openai",
		APIKey:         "oauth-access-token",
		CredentialMode: CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{
			SubscriptionVendorConfigKey: SubscriptionVendorCodex,
			CodexAccountIDConfigKey:     "acct-123",
		},
	}
}

func TestCodexOAuthRequestShapeAndStreamTranslation(t *testing.T) {
	captured, stream := runCodexCall(t, codexOAuthConfig(), &UpstreamRequest{
		Model:  "gpt-5-codex",
		Stream: true,
		Messages: []map[string]any{
			{"role": "system", "content": "Be terse."},
			{"role": "developer", "content": "Use the repo layout."},
			{"role": "user", "content": "hi"},
			{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "lookup", "arguments": "{\"q\":\"y\"}"}},
			}},
			{"role": "tool", "tool_call_id": "call_1", "content": "result-y"},
		},
		Extra: map[string]any{
			"temperature": 0.7,
			"max_tokens":  512,
			"tools": []any{map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "lookup",
					"description": "look something up",
					"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
				},
			}},
			"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
		},
	})

	if captured.Path != "/backend-api/codex/responses" {
		t.Fatalf("path = %q, want the Codex backend responses path", captured.Path)
	}
	for header, want := range map[string]string{
		"Authorization":      "Bearer oauth-access-token",
		"originator":         "codex_cli_rs",
		"OpenAI-Beta":        "responses=experimental",
		"ChatGPT-Account-Id": "acct-123",
		"version":            codexClientVersion,
		"Accept":             "text/event-stream",
	} {
		if got := captured.Headers.Get(header); got != want {
			t.Fatalf("header %s = %q, want %q", header, got, want)
		}
	}
	if ua := captured.Headers.Get("User-Agent"); !strings.HasPrefix(ua, "codex_cli_rs/"+codexClientVersion) {
		t.Fatalf("User-Agent = %q, want the paired codex_cli_rs identity", ua)
	}

	body := captured.Body
	if body["stream"] != true || body["store"] != false {
		t.Fatalf("stream/store = %v/%v, want forced stream with store=false", body["stream"], body["store"])
	}
	instructions, _ := body["instructions"].(string)
	if !strings.Contains(instructions, "Be terse.") || !strings.Contains(instructions, "Use the repo layout.") {
		t.Fatalf("instructions = %q, want system and developer text", instructions)
	}
	if _, hasTemperature := body["temperature"]; hasTemperature {
		t.Fatalf("reasoning model must not carry temperature: %v", body)
	}
	if body["max_output_tokens"] != float64(512) {
		t.Fatalf("max_output_tokens = %v, want 512 from max_tokens", body["max_output_tokens"])
	}
	input, _ := body["input"].([]any)
	if len(input) != 3 {
		t.Fatalf("input = %v, want user + function_call + function_call_output", body["input"])
	}
	first, _ := input[0].(map[string]any)
	if first["role"] != "user" {
		t.Fatalf("first input item = %v, want the user turn", first)
	}
	second, _ := input[1].(map[string]any)
	if second["type"] != "function_call" || second["call_id"] != "call_1" || second["name"] != "lookup" {
		t.Fatalf("second input item = %v, want the prior function call", second)
	}
	third, _ := input[2].(map[string]any)
	if third["type"] != "function_call_output" || third["call_id"] != "call_1" || third["output"] != "result-y" {
		t.Fatalf("third input item = %v, want the tool result", third)
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want one flattened tool", body["tools"])
	}
	tool, _ := tools[0].(map[string]any)
	if tool["type"] != "function" || tool["name"] != "lookup" {
		t.Fatalf("tool = %v, want the flattened Responses shape", tool)
	}
	if _, nested := tool["function"]; nested {
		t.Fatalf("tool must not keep the chat function wrapper: %v", tool)
	}
	choice, _ := body["tool_choice"].(map[string]any)
	if choice["type"] != "function" || choice["name"] != "lookup" {
		t.Fatalf("tool_choice = %v, want the flattened Responses shape", body["tool_choice"])
	}

	for _, want := range []string{
		`"object":"chat.completion.chunk"`,
		`"content":"Hel"`,
		`"content":"lo"`,
		`"name":"lookup"`,
		`"finish_reason":"tool_calls"`,
		`"prompt_tokens":11`,
		`"completion_tokens":7`,
		"data: [DONE]",
	} {
		if !strings.Contains(stream, want) {
			t.Fatalf("translated stream missing %q:\n%s", want, stream)
		}
	}
}

func TestCodexOAuthNonStreamingAggregates(t *testing.T) {
	_, raw := runCodexCall(t, codexOAuthConfig(), &UpstreamRequest{
		Model:    "gpt-5-codex",
		Stream:   false,
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})

	var completion struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Role      string `json:"role"`
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &completion); err != nil {
		t.Fatalf("decode aggregated completion: %v\n%s", err, raw)
	}
	if completion.Object != "chat.completion" || len(completion.Choices) != 1 {
		t.Fatalf("completion = %s, want one chat.completion choice", raw)
	}
	choice := completion.Choices[0]
	if choice.Message.Content != "Hello" {
		t.Fatalf("content = %q, want the aggregated deltas", choice.Message.Content)
	}
	if len(choice.Message.ToolCalls) != 1 || choice.Message.ToolCalls[0].ID != "call_9" ||
		choice.Message.ToolCalls[0].Function.Arguments != `{"q":"x"}` {
		t.Fatalf("tool_calls = %+v, want the aggregated function call", choice.Message.ToolCalls)
	}
	if choice.FinishReason != "tool_calls" {
		t.Fatalf("finish_reason = %q, want tool_calls", choice.FinishReason)
	}
	if completion.Usage.PromptTokens != 11 || completion.Usage.CompletionTokens != 7 {
		t.Fatalf("usage = %+v, want 11/7 from the terminal event", completion.Usage)
	}
}

func TestOpenAIAPIKeyModeUnchanged(t *testing.T) {
	var captured capturedCodexCall
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.Path = r.URL.Path
		captured.Headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &captured.Body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	executor := &OpenAIExecutor{}
	resp, err := executor.ChatCompletions(context.Background(), &ProviderConfig{
		ProviderType:   "openai",
		BaseURL:        server.URL,
		APIKey:         "sk-plain-key",
		CredentialMode: CredentialModeAPIKey,
	}, &UpstreamRequest{
		Model:    "gpt-5-codex",
		Messages: []map[string]any{{"role": "system", "content": "Be terse."}, {"role": "user", "content": "hi"}},
		Extra:    map[string]any{"temperature": 0.7},
	})
	if err != nil {
		t.Fatalf("ChatCompletions failed: %v", err)
	}
	defer resp.Body.Close()

	if captured.Path != "/v1/chat/completions" {
		t.Fatalf("path = %q, want the plain chat/completions path", captured.Path)
	}
	for _, header := range []string{"originator", "OpenAI-Beta", "ChatGPT-Account-Id", "version"} {
		if got := captured.Headers.Get(header); got != "" {
			t.Fatalf("API-key mode must not send %s, got %q", header, got)
		}
	}
	if got := captured.Headers.Get("Authorization"); got != "Bearer sk-plain-key" {
		t.Fatalf("Authorization = %q, want the API key", got)
	}
	if captured.Body["temperature"] != 0.7 {
		t.Fatalf("temperature = %v, want it passed through untouched", captured.Body["temperature"])
	}
	if _, hasInput := captured.Body["input"]; hasInput {
		t.Fatalf("API-key body must stay chat-shaped, got %v", captured.Body)
	}
	messages, _ := captured.Body["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %v, want the original two messages", captured.Body["messages"])
	}
}

func TestCodexDetectionAndEndpoint(t *testing.T) {
	cases := []struct {
		name   string
		config *ProviderConfig
		want   bool
	}{
		{"marker", codexOAuthConfig(), true},
		{"legacy openai oauth", &ProviderConfig{ProviderType: "openai", BaseURL: "https://api.openai.com/v1", CredentialMode: CredentialModeOAuth}, true},
		{"api key", &ProviderConfig{ProviderType: "openai", BaseURL: "https://api.openai.com/v1", CredentialMode: CredentialModeAPIKey}, false},
		{"other vendor oauth", &ProviderConfig{ProviderType: "openrouter", BaseURL: "https://openrouter.ai/api/v1", CredentialMode: CredentialModeOAuth}, false},
		{"no mode", &ProviderConfig{ProviderType: "openai", BaseURL: "https://api.openai.com/v1"}, false},
	}
	for _, tc := range cases {
		if got := isCodexSubscriptionChannel(tc.config); got != tc.want {
			t.Fatalf("%s: isCodexSubscriptionChannel = %v, want %v", tc.name, got, tc.want)
		}
	}

	legacy := &ProviderConfig{ProviderType: "openai", BaseURL: "https://api.openai.com/v1", CredentialMode: CredentialModeOAuth}
	if got := codexEndpoint(legacy); got != "https://chatgpt.com/backend-api/codex/responses" {
		t.Fatalf("endpoint = %q, want the ChatGPT backend", got)
	}
	override := &ProviderConfig{
		ProviderType:           "openai",
		CredentialMode:         CredentialModeOAuth,
		ProviderSpecificConfig: map[string]string{CodexResponsesURLConfigKey: "https://proxy.example/responses"},
	}
	if got := codexEndpoint(override); got != "https://proxy.example/responses" {
		t.Fatalf("endpoint = %q, want the explicit override", got)
	}
}

func TestExtractCodexAccountID(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(
		`{"sub":"user-1","https://api.openai.com/auth":{"chatgpt_account_id":"acct-xyz","chatgpt_plan_type":"plus"}}`))
	if got := extractCodexAccountID("header." + payload + ".signature"); got != "acct-xyz" {
		t.Fatalf("extractCodexAccountID = %q, want acct-xyz", got)
	}
	for _, bad := range []string{"", "not-a-jwt", "a.!!!.c", "a." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"x"}`)) + ".c"} {
		if got := extractCodexAccountID(bad); got != "" {
			t.Fatalf("extractCodexAccountID(%q) = %q, want empty", bad, got)
		}
	}
}

// Refresh responses carrying an id_token must capture the account
// id, and a later refresh without one must not drop it.
func TestCodexRefreshCapturesAccountID(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(
		`{"https://api.openai.com/auth":{"chatgpt_account_id":"acct-refresh"}}`))
	idToken := "header." + payload + ".signature"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-1","expires_in":3600,"token_type":"Bearer","id_token":"` + idToken + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at-2","refresh_token":"rt-2","expires_in":3600,"token_type":"Bearer"}`))
	}))
	defer server.Close()

	refresher := NewOAuthTokenRefresher(0)
	info, err := refresher.RefreshNow("ch-1", "rt-0", CodexOAuthClientID, "", server.URL)
	if err != nil {
		t.Fatalf("RefreshNow failed: %v", err)
	}
	if info.ChatGPTAccountID != "acct-refresh" {
		t.Fatalf("ChatGPTAccountID = %q, want acct-refresh", info.ChatGPTAccountID)
	}
	info, err = refresher.RefreshNow("ch-1", "rt-1", CodexOAuthClientID, "", server.URL)
	if err != nil {
		t.Fatalf("second RefreshNow failed: %v", err)
	}
	if info.ChatGPTAccountID != "acct-refresh" {
		t.Fatalf("ChatGPTAccountID after id_token-less refresh = %q, want it preserved", info.ChatGPTAccountID)
	}
}
