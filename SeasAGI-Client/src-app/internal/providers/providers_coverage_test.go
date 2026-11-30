package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func readCloser(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(data)
}

func closedServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	u := srv.URL
	srv.Close()
	return u
}

func assertProviderError(t *testing.T, err error, wantStatus int, wantRetry bool) *ProviderError {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("expected *ProviderError, got %T: %v", err, err)
	}
	if wantStatus != 0 && pe.StatusCode != wantStatus {
		t.Fatalf("StatusCode = %d, want %d", pe.StatusCode, wantStatus)
	}
	if pe.Retryable != wantRetry {
		t.Fatalf("Retryable = %v, want %v", pe.Retryable, wantRetry)
	}
	return pe
}

type failReadCloser struct{ err error }

func (f failReadCloser) Read([]byte) (int, error) { return 0, f.err }
func (f failReadCloser) Close() error             { return nil }

// ---------------------------------------------------------------------------
// adapter.go: resolution & error types
// ---------------------------------------------------------------------------

func TestProviderErrorErrorString(t *testing.T) {
	err := &ProviderError{Type: "x", Message: "boom"}
	if err.Error() != "boom" {
		t.Fatalf("Error() = %q", err.Error())
	}
}

func TestGetAdapterAndResolveExecutor(t *testing.T) {
	if got := GetAdapter("gemini").Name(); got != "gemini" {
		t.Fatalf("GetAdapter(gemini) = %q", got)
	}

	if got := ResolveExecutor(nil).Name(); got != "openai" {
		t.Fatalf("nil config -> %q, want openai", got)
	}
	if got := ResolveExecutor(&ProviderConfig{ChannelType: "platform"}).Name(); got != "platform" {
		t.Fatalf("platform channel -> %q", got)
	}
	if got := ResolveExecutor(&ProviderConfig{ProviderType: "anthropic"}).Name(); got != "anthropic" {
		t.Fatalf("anthropic -> %q", got)
	}
	if got := ResolveExecutor(&ProviderConfig{ProviderType: "deepseek"}).Name(); got != "deepseek" {
		t.Fatalf("deepseek -> %q", got)
	}
	// unknown provider type but Azure-shaped → azure
	if got := ResolveExecutor(&ProviderConfig{ProviderType: "custom", ProviderSpecificConfig: map[string]string{"deployment_name": "d"}}).Name(); got != "azure-openai" {
		t.Fatalf("azure-shaped -> %q", got)
	}
	// unknown provider type but anthropic protocol → anthropic
	if got := ResolveExecutor(&ProviderConfig{ProviderType: "custom", ProviderSpecificConfig: map[string]string{"protocol": "anthropic"}}).Name(); got != "anthropic" {
		t.Fatalf("anthropic-shaped -> %q", got)
	}
	// fully unknown → openai
	if got := ResolveExecutor(&ProviderConfig{ProviderType: "custom"}).Name(); got != "openai" {
		t.Fatalf("unknown -> %q", got)
	}
}

func TestLooksLikeAzureAndAnthropic(t *testing.T) {
	if looksLikeAzure(nil) || looksLikeAnthropic(nil) {
		t.Fatal("nil config should not look like azure/anthropic")
	}
	if !looksLikeAzure(&ProviderConfig{ProviderType: "Azure-OpenAI"}) {
		t.Fatal("case-insensitive azure provider type")
	}
	if !looksLikeAzure(&ProviderConfig{ProviderSpecificConfig: map[string]string{"deployment_name": " dep "}}) {
		t.Fatal("deployment_name should signal azure")
	}
	if !looksLikeAnthropic(&ProviderConfig{ProviderSpecificConfig: map[string]string{"protocol": "ANTHROPIC"}}) {
		t.Fatal("protocol anthropic should signal anthropic")
	}
}

func TestSecureRedirectPolicy(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err := secureRedirectPolicy(req, nil); err != nil {
		t.Fatalf("secureRedirectPolicy: %v", err)
	}
}

func TestBuildAzureChatURLDefaults(t *testing.T) {
	got := buildAzureChatURL("https://example.com/", "my dep", "")
	want := "https://example.com/openai/deployments/my%20dep/chat/completions?api-version=2024-02-01"
	if got != want {
		t.Fatalf("buildAzureChatURL = %q, want %q", got, want)
	}
}

func TestAnthropicVersion(t *testing.T) {
	if got := anthropicVersion(nil); got != "2023-06-01" {
		t.Fatalf("nil version = %q", got)
	}
	if got := anthropicVersion(&ProviderConfig{}); got != "2023-06-01" {
		t.Fatalf("empty version = %q", got)
	}
	cfg := &ProviderConfig{ProviderSpecificConfig: map[string]string{"anthropic_version": " 2024-01-01 "}}
	if got := anthropicVersion(cfg); got != "2024-01-01" {
		t.Fatalf("custom version = %q", got)
	}
}

func TestAnthropicMaxTokens(t *testing.T) {
	cases := []struct {
		extra map[string]any
		want  int
	}{
		{nil, 4096},
		{map[string]any{}, 4096},
		{map[string]any{"max_tokens": float64(100)}, 100},
		{map[string]any{"max_tokens": float64(0)}, 4096},
		{map[string]any{"max_tokens": 50}, 50},
		{map[string]any{"max_tokens": 0}, 4096},
		{map[string]any{"max_tokens": "100"}, 4096},
	}
	for i, tc := range cases {
		if got := anthropicMaxTokens(tc.extra); got != tc.want {
			t.Errorf("case %d: anthropicMaxTokens = %d, want %d", i, got, tc.want)
		}
	}
}

func TestExtractSystemPrompt(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "hello"},
		{"role": "system", "content": "  be nice  "},
		{"role": "system", "content": []any{
			map[string]any{"type": "text", "text": " second "},
			map[string]any{"type": "text", "text": "   "},
			"not-a-map",
		}},
		{"role": "system", "content": "   "},
	}
	if got := extractSystemPrompt(messages); got != "be nice\n\nsecond" {
		t.Fatalf("extractSystemPrompt = %q", got)
	}
	if got := extractSystemPrompt(nil); got != "" {
		t.Fatalf("nil messages = %q", got)
	}
}

func TestChatUsage(t *testing.T) {
	usage := chatUsage(1, 2, true)
	if usage["total_tokens"] != 3 || usage["cost_estimated"] != true {
		t.Fatalf("unexpected usage %#v", usage)
	}
	plain := chatUsage(1, 2, false)
	if _, ok := plain["cost_estimated"]; ok {
		t.Fatal("non-estimated usage must not set cost_estimated")
	}
}

func TestAnthropicFinishReason(t *testing.T) {
	cases := map[string]string{
		"end_turn":      "stop",
		"stop_sequence": "stop",
		"max_tokens":    "length",
		"tool_use":      "tool_calls",
		"weird":         "stop",
	}
	for in, want := range cases {
		if got := anthropicFinishReason(in); got != want {
			t.Errorf("anthropicFinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAnthropicToolArguments(t *testing.T) {
	cases := []struct {
		raw  json.RawMessage
		want string
	}{
		{nil, "{}"},
		{json.RawMessage("null"), "{}"},
		{json.RawMessage(`{ "a" : 1 }`), `{"a":1}`},
		{json.RawMessage(`not-json`), `not-json`},
	}
	for _, tc := range cases {
		if got := anthropicToolArguments(tc.raw); got != tc.want {
			t.Errorf("anthropicToolArguments(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestToAnthropicTools(t *testing.T) {
	list := []any{
		map[string]any{"name": "native", "input_schema": map[string]any{"type": "object"}},
		map[string]any{"function": map[string]any{
			"name":        "fn",
			"description": "desc",
			"parameters":  map[string]any{"type": "object"},
		}},
		map[string]any{"function": map[string]any{"name": "no_params"}},
		map[string]any{"not_a_function": true},
		"skipped",
	}
	out, ok := toAnthropicTools(list).([]map[string]any)
	if !ok || len(out) != 4 {
		t.Fatalf("toAnthropicTools returned %#v", out)
	}
	if _, has := out[0]["input_schema"]; !has {
		t.Error("native input_schema tool must be kept as-is")
	}
	if out[1]["name"] != "fn" || out[1]["description"] != "desc" {
		t.Errorf("converted tool = %#v", out[1])
	}
	if out[2]["input_schema"] == nil {
		t.Error("missing parameters should get a default input_schema")
	}

	// []map[string]any input is normalized
	typed := []map[string]any{{"function": map[string]any{"name": "x"}}}
	if got, ok := toAnthropicTools(typed).([]map[string]any); !ok || len(got) != 1 {
		t.Fatalf("typed slice conversion failed: %#v", got)
	}

	// Non-slice input returns as-is
	if got := toAnthropicTools("raw"); got != "raw" {
		t.Fatalf("non-slice should be returned as-is, got %#v", got)
	}
}

func TestToAnthropicToolChoice(t *testing.T) {
	if got := toAnthropicToolChoice("required"); got.(map[string]any)["type"] != "any" {
		t.Errorf("required -> %#v", got)
	}
	if got := toAnthropicToolChoice("none"); got.(map[string]any)["type"] != "none" {
		t.Errorf("none -> %#v", got)
	}
	if got := toAnthropicToolChoice("auto"); got.(map[string]any)["type"] != "auto" {
		t.Errorf("auto -> %#v", got)
	}
	if got := toAnthropicToolChoice("other"); got.(map[string]any)["type"] != "auto" {
		t.Errorf("other string -> %#v", got)
	}
	fnChoice := map[string]any{"function": map[string]any{"name": "lookup"}}
	if got := toAnthropicToolChoice(fnChoice).(map[string]any); got["type"] != "tool" || got["name"] != "lookup" {
		t.Errorf("function choice -> %#v", got)
	}
	typed := map[string]any{"type": "auto"}
	if got := toAnthropicToolChoice(typed); got.(map[string]any)["type"] != "auto" {
		t.Errorf("typed choice -> %#v", got)
	}
	invalid := map[string]any{"type": "bogus"}
	if got := toAnthropicToolChoice(invalid); got.(map[string]any)["type"] != "bogus" {
		t.Errorf("invalid typed choice should be returned unchanged: %#v", got)
	}
	if got := toAnthropicToolChoice(42); got != 42 {
		t.Errorf("unhandled type should be returned unchanged: %#v", got)
	}
}

func TestWriteSSEChunkErrors(t *testing.T) {
	var buf strings.Builder
	if err := writeSSEChunk(&buf, map[string]any{"a": 1}); err != nil {
		t.Fatalf("writeSSEChunk: %v", err)
	}
	if !strings.HasPrefix(buf.String(), "data: ") {
		t.Fatalf("unexpected chunk %q", buf.String())
	}
	if err := writeSSEChunk(&buf, map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("expected marshal error")
	}
	if err := writeSSEChunk(failWriter{}, map[string]any{"a": 1}); err == nil {
		t.Fatal("expected writer error")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestAdapterClassifyHelpers(t *testing.T) {
	if _, _, err := encodeJSONBody(func() {}); err == nil {
		t.Fatal("encodeJSONBody with unsupported value should fail")
	}
	if _, _, err := encodeJSONBody(map[string]any{"ok": true}); err != nil {
		t.Fatalf("encodeJSONBody: %v", err)
	}

	pe := classifyError(errors.New("dial failed"))
	if pe.Type != "network_error" || !pe.Retryable {
		t.Fatalf("classifyError = %#v", pe)
	}

	empty := classifyStatusError(http.StatusInternalServerError, io.NopCloser(strings.NewReader("   ")))
	if empty.Message != "upstream returned status 500" || !empty.Retryable {
		t.Fatalf("classifyStatusError empty = %#v", empty)
	}

	retryable := map[int]bool{408: true, 429: true, 502: true, 503: true, 504: true, 500: true, 400: false, 401: false}
	for code, want := range retryable {
		if got := isRetryableStatus(code); got != want {
			t.Errorf("isRetryableStatus(%d) = %v, want %v", code, got, want)
		}
	}

	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	applyStandardAuth(req, "")
	if req.Header.Get("Authorization") != "" {
		t.Fatal("empty token must not set Authorization")
	}
	applyStandardAuth(req, "tok")
	if req.Header.Get("Authorization") != "Bearer tok" {
		t.Fatalf("Authorization = %q", req.Header.Get("Authorization"))
	}

	req2, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	forwardProviderHeaders(req2, map[string]string{
		"header.X-Test": "v",
		"header.":       "ignored",
		"header.Empty":  "",
		"other":         "ignored",
	}, "header.")
	if req2.Header.Get("X-Test") != "v" {
		t.Fatalf("X-Test = %q", req2.Header.Get("X-Test"))
	}
	if len(req2.Header) != 1 {
		t.Fatalf("unexpected headers: %#v", req2.Header)
	}
}

// ---------------------------------------------------------------------------
// OpenAI executor
// ---------------------------------------------------------------------------

func TestOpenAIChatCompletionsSuccess(t *testing.T) {
	var seenBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Openai-Organization"); got != "org-1" {
			t.Errorf("Openai-Organization = %q", got)
		}
		if got := r.Header.Get("X-Extra"); got != "yes" {
			t.Errorf("X-Extra = %q", got)
		}
		_ = json.NewDecoder(r.Body).Decode(&seenBody)
		w.Header().Set("X-Upstream", "1")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	adapter := &OpenAIExecutor{}
	if adapter.Name() != "openai" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{
		BaseURL:                srv.URL,
		APIKey:                 "sk-test",
		ProviderSpecificConfig: map[string]string{"organization": "org-1", "header.X-Extra": "yes"},
	}
	req := &UpstreamRequest{
		Model:    "gpt-4",
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
		Stream:   true,
		Extra:    map[string]any{"temperature": 0.5},
	}
	resp, err := adapter.ChatCompletions(context.Background(), config, req)
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	if resp.Status != http.StatusOK || resp.Headers.Get("X-Upstream") != "1" {
		t.Fatalf("response = %#v", resp)
	}
	if body := readCloser(t, resp.Body); body != `{"ok":true}` {
		t.Fatalf("body = %q", body)
	}
	if seenBody["model"] != "gpt-4" || seenBody["stream"] != true || seenBody["temperature"] != 0.5 {
		t.Fatalf("upstream body = %#v", seenBody)
	}
}

func TestOpenAIChatCompletionsErrors(t *testing.T) {
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer statusSrv.Close()

	adapter := &OpenAIExecutor{}
	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: statusSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusTooManyRequests, true)

	_, err = adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, 0, true)

	_, err = adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"})
	if err == nil {
		t.Fatal("invalid base URL should fail request construction")
	}

	_, err = adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: statusSrv.URL}, &UpstreamRequest{
		Model: "m",
		Extra: map[string]any{"bad": func() {}},
	})
	if err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}
}

func TestOpenAIListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m1","object":"model"}]}`))
	}))
	defer srv.Close()

	adapter := &OpenAIExecutor{}
	models, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m1" {
		t.Fatalf("models = %#v", models)
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer badJSON.Close()
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err == nil {
		t.Fatal("invalid JSON should fail decoding")
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer errSrv.Close()
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusBadGateway, true)

	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
}

func TestOpenAIGenericPost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	adapter := &OpenAIExecutor{}
	resp, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: srv.URL, APIKey: "sk"}, "/v1/embeddings", []byte(`{}`))
	if err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
	if resp.Status != http.StatusCreated {
		t.Fatalf("status = %d", resp.Status)
	}
	_ = readCloser(t, resp.Body)
}

func TestGenericPostErrors(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer errSrv.Close()

	adapter := &OpenAIExecutor{}
	_, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, "/x", []byte(`{}`))
	assertProviderError(t, err, http.StatusForbidden, false)

	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: "://bad"}, "/x", nil); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
}

// ---------------------------------------------------------------------------
// Platform executor
// ---------------------------------------------------------------------------

func TestPlatformExecutor(t *testing.T) {
	var streamAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			streamAccept = r.Header.Get("Accept")
			if r.Header.Get("Authorization") != "Bearer pt" {
				t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"pm"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &PlatformExecutor{}
	if adapter.Name() != "platform" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{BaseURL: srv.URL, PlatformToken: "pt"}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "m", Messages: []map[string]any{{"role": "user"}}, Stream: true,
		Extra: map[string]any{"x": 1},
	})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)
	if streamAccept != "text/event-stream" {
		t.Fatalf("Accept = %q", streamAccept)
	}

	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}
}

func TestPlatformExecutorErrors(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusServiceUnavailable)
	}))
	defer errSrv.Close()

	adapter := &PlatformExecutor{}
	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusServiceUnavailable, true)
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusServiceUnavailable, true)

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err == nil {
		t.Fatal("invalid JSON should fail decoding")
	}

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{
		Model: "m", Extra: map[string]any{"bad": func() {}},
	}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}
	// invalid URL for both endpoints
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}

	if resp, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: errSrv.URL, PlatformToken: "pt"}, "/x", []byte(`{}`)); err == nil || resp != nil {
		t.Fatal("GenericPost should propagate upstream error")
	}
}

// ---------------------------------------------------------------------------
// Azure executor
// ---------------------------------------------------------------------------

func TestAzureExecutor(t *testing.T) {
	var gotPath, gotQuery, gotAPIKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAPIKey = r.Header.Get("api-key")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	adapter := &AzureOpenAIExecutor{}
	if adapter.Name() != "azure-openai" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{
		BaseURL:                srv.URL,
		APIKey:                 "az-key",
		ProviderSpecificConfig: map[string]string{"deployment_name": "dep", "api_version": "2024-06-01"},
	}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{Model: "m", Messages: []map[string]any{{"role": "user"}}})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)
	if gotPath != "/openai/deployments/dep/chat/completions" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotQuery != "api-version=2024-06-01" {
		t.Fatalf("query = %q", gotQuery)
	}
	if gotAPIKey != "az-key" {
		t.Fatalf("api-key = %q", gotAPIKey)
	}

	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 || models[0].ID != "dep" || models[0].OwnedBy != "azure-openai" {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}
}

func TestAzureExecutorRequiresDeployment(t *testing.T) {
	adapter := &AzureOpenAIExecutor{}
	config := &ProviderConfig{BaseURL: "https://example.com"}
	if _, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("missing deployment_name should fail ChatCompletions")
	}
	if _, err := adapter.ListModels(context.Background(), config); err == nil {
		t.Fatal("missing deployment_name should fail ListModels")
	}
}

func TestAzureExecutorErrors(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer errSrv.Close()
	config := func(base string) *ProviderConfig {
		return &ProviderConfig{BaseURL: base, ProviderSpecificConfig: map[string]string{"deployment_name": "d"}}
	}
	adapter := &AzureOpenAIExecutor{}
	_, err := adapter.ChatCompletions(context.Background(), config(errSrv.URL), &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusForbidden, false)
	if _, err := adapter.ChatCompletions(context.Background(), config(closedServerURL(t)), &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), config("://bad"), &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), config(errSrv.URL), &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}
	if _, err := adapter.GenericPost(context.Background(), config(closedServerURL(t)), "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
}

// ---------------------------------------------------------------------------
// Anthropic executor
// ---------------------------------------------------------------------------

func TestAnthropicChatCompletionsNonStream(t *testing.T) {
	var upstream map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("anthropic-version") != "2024-01-01" {
			t.Errorf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}
		if r.Header.Get("x-api-key") != "ak" || r.Header.Get("Authorization") != "Bearer ak" {
			t.Errorf("auth headers = %q / %q", r.Header.Get("x-api-key"), r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&upstream)
		_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant",` +
			`"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"tu1","name":"fn","input":{"a":1}}],` +
			`"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":4}}`))
	}))
	defer srv.Close()

	adapter := &AnthropicExecutor{}
	if adapter.Name() != "anthropic" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{
		BaseURL:                srv.URL,
		APIKey:                 "ak",
		ProviderSpecificConfig: map[string]string{"anthropic_version": "2024-01-01"},
	}
	req := &UpstreamRequest{
		Model: "claude",
		Messages: []map[string]any{
			{"role": "system", "content": "be helpful"},
			{"role": "user", "content": "hello"},
		},
		Extra: map[string]any{
			"max_tokens":  float64(128),
			"temperature": 0.2,
			"model":       "ignored",
			"tools": []any{
				map[string]any{"function": map[string]any{"name": "fn", "parameters": map[string]any{"type": "object"}}},
			},
			"tool_choice": map[string]any{"function": map[string]any{"name": "fn"}},
		},
	}
	resp, err := adapter.ChatCompletions(context.Background(), config, req)
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	if resp.Status != http.StatusOK || resp.Headers.Get("Content-Type") != "application/json" {
		t.Fatalf("response = %#v", resp)
	}
	body := readCloser(t, resp.Body)
	var translated struct {
		Choices []struct {
			Message struct {
				Content   string           `json:"content"`
				ToolCalls []map[string]any `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal([]byte(body), &translated); err != nil {
		t.Fatalf("unmarshal translated body: %v", err)
	}
	if translated.Choices[0].Message.Content != "hi" || translated.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("translated = %#v", translated)
	}
	if len(translated.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v", translated.Choices[0].Message.ToolCalls)
	}

	// The upstream body must carry the Anthropic-specific shape.
	if upstream["system"] != "be helpful" {
		t.Errorf("system = %#v", upstream["system"])
	}
	if upstream["max_tokens"] != float64(128) {
		t.Errorf("max_tokens = %#v", upstream["max_tokens"])
	}
	if upstream["model"] != "claude" {
		t.Errorf("blocked model field was overwritten: %#v", upstream["model"])
	}
	if _, ok := upstream["temperature"]; !ok {
		t.Error("temperature should be forwarded")
	}
	if _, ok := upstream["tool_choice"].(map[string]any); !ok {
		t.Errorf("tool_choice = %#v", upstream["tool_choice"])
	}
}

func TestAnthropicChatCompletionsNoAPIKeyAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("no key should be set")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeAnthropicSSE(w)
	}))
	defer srv.Close()

	adapter := &AnthropicExecutor{}
	resp, err := adapter.ChatCompletions(context.Background(),
		&ProviderConfig{BaseURL: srv.URL},
		&UpstreamRequest{Model: "claude", Stream: true, Messages: []map[string]any{{"role": "user", "content": "hi"}}})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	if resp.Headers.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %q", resp.Headers.Get("Content-Type"))
	}
	body := readCloser(t, resp.Body)
	if !strings.Contains(body, `"tool_calls"`) {
		t.Fatalf("stream should contain tool_calls: %s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("stream should end with DONE: %s", body)
	}
}

func TestAnthropicChatCompletionsErrors(t *testing.T) {
	adapter := &AnthropicExecutor{}
	config := &ProviderConfig{BaseURL: closedServerURL(t)}
	if _, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusBadRequest)
	}))
	defer errSrv.Close()
	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusBadRequest, false)

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer badJSON.Close()
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid upstream JSON should fail translation")
	}

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}
}

func TestAnthropicListModels(t *testing.T) {
	var status int32 = http.StatusOK
	var body atomic.Value
	body.Store(`{"data":[{"id":"claude-1","object":"model"}]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}
		if r.Header.Get("x-api-key") != "ak" {
			t.Errorf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		w.WriteHeader(int(atomic.LoadInt32(&status)))
		_, _ = w.Write([]byte(body.Load().(string)))
	}))
	defer srv.Close()

	adapter := &AnthropicExecutor{}
	config := &ProviderConfig{BaseURL: srv.URL, APIKey: "ak"}
	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 || models[0].ID != "claude-1" {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}

	// invalid JSON → empty slice, no error
	body.Store("not-json")
	models, err = adapter.ListModels(context.Background(), config)
	if err != nil || models == nil || len(models) != 0 {
		t.Fatalf("invalid JSON should yield empty slice: %#v, %v", models, err)
	}

	atomic.StoreInt32(&status, http.StatusUnauthorized)
	_, err = adapter.ListModels(context.Background(), config)
	assertProviderError(t, err, http.StatusUnauthorized, false)

	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
}

// writeAnthropicSSE emits a representative Anthropic SSE stream, including
// malformed events that translation must skip.
func writeAnthropicSSE(w http.ResponseWriter) {
	events := []string{
		"event: message_start\ndata: {\"message\":{\"usage\":{\"input_tokens\":7}}}\n\n",
		"event: content_block_start\ndata: {\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\n",
		"event: content_block_delta\ndata: {\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi \"}}\n\n",
		"event: content_block_start\ndata: not-json\n\n",
		"event: content_block_start\ndata: {\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu1\",\"name\":\"lookup\"}}\n\n",
		"event: content_block_delta\ndata: {\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":1}\"}}\n\n",
		"event: content_block_delta\ndata: not-json\n\n",
		"event: content_block_delta\ndata: {\"index\":9,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{}\"}}\n\n",
		"event: content_block_delta\ndata: {\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"\"}}\n\n",
		"event: message_delta\ndata: nope\n\n",
		"event: message_delta\ndata: {\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":9}}\n\n",
		"event: ignored\ndata: {}\n\n",
		"event: message_stop\ndata: {}\n\n",
	}
	for _, e := range events {
		_, _ = io.WriteString(w, e)
	}
}

func TestTranslateAnthropicResponseToolUseWithoutID(t *testing.T) {
	upstream := `{"id":"msg_2","content":[{"type":"tool_use","name":"fn","input":null}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
	body, headers, err := translateAnthropicResponse(io.NopCloser(strings.NewReader(upstream)), "m")
	if err != nil {
		t.Fatalf("translateAnthropicResponse: %v", err)
	}
	if headers.Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", headers.Get("Content-Type"))
	}
	out := readCloser(t, body)
	if !strings.Contains(out, `"tool_calls"`) || !strings.Contains(out, "toolu_") {
		t.Fatalf("missing generated tool id: %s", out)
	}

	if _, _, err := translateAnthropicResponse(io.NopCloser(strings.NewReader("not-json")), "m"); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}

func TestTranslateAnthropicStreamScannerError(t *testing.T) {
	reader, _ := translateAnthropicStream(failReadCloser{err: errors.New("boom")}, "m")
	if _, err := io.ReadAll(reader); err == nil {
		t.Fatal("expected stream error to propagate")
	}
}

// ---------------------------------------------------------------------------
// DeepSeek executor
// ---------------------------------------------------------------------------

func TestDeepSeekExecutor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer dk" {
				t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-chat"}]}`))
		case "/v1/custom":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &DeepSeekExecutor{}
	if adapter.Name() != "deepseek" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{BaseURL: srv.URL, APIKey: "dk"}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "deepseek-chat", Messages: []map[string]any{{"role": "user"}}, Extra: map[string]any{"x": 1},
	})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)

	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}

	if _, err := adapter.GenericPost(context.Background(), config, "/v1/custom", []byte(`{}`)); err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
}

func TestDeepSeekExecutorErrors(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	adapter := &DeepSeekExecutor{}

	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusInternalServerError, true)
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusInternalServerError, true)

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err == nil {
		t.Fatal("invalid JSON should fail decoding")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: "://bad"}, "/x", nil); err == nil {
		t.Fatal("GenericPost invalid URL should fail")
	}
}

func TestExtractReasoningContent(t *testing.T) {
	withReasoning := `{"choices":[{"message":{"role":"assistant","content":"hi","reasoning_content":"thinking"}}]}`
	rc, body, err := ExtractReasoningContent(io.NopCloser(strings.NewReader(withReasoning)))
	if err != nil {
		t.Fatalf("ExtractReasoningContent: %v", err)
	}
	if rc != "thinking" {
		t.Fatalf("reasoning = %q", rc)
	}
	cleaned := readCloser(t, body)
	if strings.Contains(cleaned, "reasoning_content") {
		t.Fatalf("reasoning_content should be removed: %s", cleaned)
	}

	for _, input := range []string{
		`{"choices":[{"message":{"content":"hi"}}]}`,
		`{"choices":[]}`,
		`not-json`,
	} {
		rc, body, err := ExtractReasoningContent(io.NopCloser(strings.NewReader(input)))
		if err != nil || rc != "" {
			t.Fatalf("input %q: rc=%q err=%v", input, rc, err)
		}
		if got := readCloser(t, body); got != input {
			t.Fatalf("input %q: body changed to %q", input, got)
		}
	}

	if _, _, err := ExtractReasoningContent(failReadCloser{err: errors.New("read failed")}); err == nil {
		t.Fatal("read error should surface")
	}
}

func TestByteReader(t *testing.T) {
	r := newReader([]byte("abc"))
	buf := make([]byte, 2)
	n, err := r.Read(buf)
	if n != 2 || err != nil || string(buf[:n]) != "ab" {
		t.Fatalf("first read = %d, %v, %q", n, err, buf[:n])
	}
	n, err = r.Read(buf)
	if n != 1 || err != nil || string(buf[:n]) != "c" {
		t.Fatalf("second read = %d, %v, %q", n, err, buf[:n])
	}
	if _, err := r.Read(buf); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Gemini executor
// ---------------------------------------------------------------------------

func TestGeminiExecutorNonStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models/gemini-pro:generateContent" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "gk" {
			t.Errorf("x-goog-api-key = %q", r.Header.Get("x-goog-api-key"))
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"MAX_TOKENS"}],` +
			`"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`))
	}))
	defer srv.Close()

	adapter := &GeminiExecutor{}
	if adapter.Name() != "gemini" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	resp, err := adapter.ChatCompletions(context.Background(),
		&ProviderConfig{BaseURL: srv.URL, APIKey: "gk"},
		&UpstreamRequest{Model: "gemini-pro", Messages: []map[string]any{{"role": "user", "content": "hi"}}})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	body := readCloser(t, resp.Body)
	if !strings.Contains(body, `"length"`) || !strings.Contains(body, "hello") {
		t.Fatalf("translated body = %s", body)
	}
}

func TestGeminiExecutorStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models/gemini-pro:streamGenerateContent" || r.URL.RawQuery != "alt=sse" {
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		writeGeminiSSE(w)
	}))
	defer srv.Close()

	adapter := &GeminiExecutor{}
	resp, err := adapter.ChatCompletions(context.Background(),
		&ProviderConfig{BaseURL: srv.URL},
		&UpstreamRequest{Model: "gemini-pro", Stream: true, Messages: []map[string]any{{"role": "user", "content": "hi"}}})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	if resp.Headers.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %q", resp.Headers.Get("Content-Type"))
	}
	body := readCloser(t, resp.Body)
	if !strings.Contains(body, "tool_calls") || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("stream output = %s", body)
	}
}

// writeGeminiSSE emits a representative Gemini alt=sse stream.
func writeGeminiSSE(w http.ResponseWriter) {
	chunks := []string{
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hello\"}]}}]}\n\n",
		"data: not-json\n\n",
		"data: [\n\n",
		"]\n\n",
		"data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"fn\",\"args\":{\"x\":1}}}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":10,\"candidatesTokenCount\":5}}\n\n",
		"data: [DONE]\n\n",
	}
	for _, c := range chunks {
		_, _ = io.WriteString(w, c)
	}
}

func TestGeminiExecutorListModelsAndGenericPost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("x-goog-api-key") != "gk" {
				t.Errorf("x-goog-api-key = %q", r.Header.Get("x-goog-api-key"))
			}
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.0-flash","displayName":"Flash"}]}`))
		case "/v1/custom":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &GeminiExecutor{}
	config := &ProviderConfig{BaseURL: srv.URL, APIKey: "gk"}
	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 || models[0].ID != "gemini-2.0-flash" {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}
	if _, err := adapter.GenericPost(context.Background(), config, "/v1/custom", []byte(`{}`)); err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
}

func TestGeminiExecutorErrors(t *testing.T) {
	adapter := &GeminiExecutor{}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusBadGateway)
	}))
	defer errSrv.Close()

	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusBadGateway, true)
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusBadGateway, true)

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if models, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err != nil || len(models) != 0 {
		t.Fatalf("invalid JSON should yield empty models: %#v, %v", models, err)
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
}

func TestGeminiFinishReasonAll(t *testing.T) {
	cases := map[string]string{
		"MAX_TOKENS":         "length",
		"SAFETY":             "content_filter",
		"RECITATION":         "content_filter",
		"BLOCKLIST":          "content_filter",
		"PROHIBITED_CONTENT": "content_filter",
		"STOP":               "stop",
		"":                   "stop",
	}
	for in, want := range cases {
		if got := geminiFinishReason(in); got != want {
			t.Errorf("geminiFinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranslateGeminiResponseEdgeCases(t *testing.T) {
	// No candidates → stop with empty message.
	body, _, err := translateGeminiResponse(io.NopCloser(strings.NewReader(`{"usageMetadata":{}}`)), "m")
	if err != nil {
		t.Fatalf("translateGeminiResponse: %v", err)
	}
	if out := readCloser(t, body); !strings.Contains(out, `"stop"`) {
		t.Fatalf("unexpected body %s", out)
	}
	if _, _, err := translateGeminiResponse(io.NopCloser(strings.NewReader("bad")), "m"); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}

// ---------------------------------------------------------------------------
// Grok executor
// ---------------------------------------------------------------------------

func TestGrokExecutor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer gk" {
				t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"grok-1"}]}`))
		case "/v1/custom":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &GrokExecutor{}
	if adapter.Name() != "grok" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{BaseURL: srv.URL, APIKey: "gk"}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "grok-1", Messages: []map[string]any{{"role": "user"}}, Extra: map[string]any{"x": 1},
	})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)
	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}
	if _, err := adapter.GenericPost(context.Background(), config, "/v1/custom", []byte(`{}`)); err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
}

func TestGrokExecutorErrors(t *testing.T) {
	adapter := &GrokExecutor{}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusUnauthorized)
	}))
	defer errSrv.Close()

	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusUnauthorized, false)
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusUnauthorized, false)

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err == nil {
		t.Fatal("invalid JSON should fail decoding")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
}

// ---------------------------------------------------------------------------
// Vertex executor
// ---------------------------------------------------------------------------

func TestVertexExecutor(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.Contains(r.URL.Path, "streamRawPredict") {
			writeGeminiSSE(w)
			return
		}
		if strings.Contains(r.URL.Path, "publishers/google/models") {
			_, _ = w.Write([]byte(`{"models":[{"name":"gemini-pro"}]}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer vk" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"STOP"}]}`))
	}))
	defer srv.Close()

	adapter := &VertexExecutor{}
	if adapter.Name() != "vertex" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{
		BaseURL:                srv.URL,
		APIKey:                 "vk",
		ProviderSpecificConfig: map[string]string{"project_id": "p1", "location": "us-central1"},
	}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "gemini-pro", Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)

	streamResp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "gemini-pro", Stream: true, Messages: []map[string]any{{"role": "user", "content": "hi"}},
	})
	if err != nil {
		t.Fatalf("stream ChatCompletions: %v", err)
	}
	_ = readCloser(t, streamResp.Body)

	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 || models[0].ID != "gemini-pro" {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}

	if _, err := adapter.GenericPost(context.Background(), config, "/v1/custom", []byte(`{}`)); err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
	if len(paths) == 0 {
		t.Fatal("no upstream request observed")
	}
}

func TestVertexExecutorErrors(t *testing.T) {
	adapter := &VertexExecutor{}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusGatewayTimeout)
	}))
	defer errSrv.Close()
	config := func(base string) *ProviderConfig {
		return &ProviderConfig{BaseURL: base, ProviderSpecificConfig: map[string]string{"project_id": "p"}}
	}

	_, err := adapter.ChatCompletions(context.Background(), config(errSrv.URL), &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusGatewayTimeout, true)
	_, err = adapter.ListModels(context.Background(), config(errSrv.URL))
	assertProviderError(t, err, http.StatusGatewayTimeout, true)

	if _, err := adapter.ChatCompletions(context.Background(), config(closedServerURL(t)), &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), config(closedServerURL(t))); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), config("://bad"), &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), config("://bad")); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), config(errSrv.URL), &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if models, err := adapter.ListModels(context.Background(), config(badJSON.URL)); err != nil || len(models) != 0 {
		t.Fatalf("invalid JSON should yield empty models: %#v, %v", models, err)
	}

	// Success response with invalid body → translation error.
	badBody := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer badBody.Close()
	if _, err := adapter.ChatCompletions(context.Background(), config(badBody.URL), &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid upstream JSON should fail translation")
	}
	if _, err := adapter.GenericPost(context.Background(), config(closedServerURL(t)), "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
}

// ---------------------------------------------------------------------------
// Ollama executor
// ---------------------------------------------------------------------------

func TestOllamaExecutor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3"}]}`))
		case "/v1/custom":
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := &OllamaExecutor{}
	if adapter.Name() != "ollama" {
		t.Fatalf("Name = %q", adapter.Name())
	}
	config := &ProviderConfig{BaseURL: srv.URL}
	resp, err := adapter.ChatCompletions(context.Background(), config, &UpstreamRequest{
		Model: "llama3", Messages: []map[string]any{{"role": "user"}}, Extra: map[string]any{"x": 1},
	})
	if err != nil {
		t.Fatalf("ChatCompletions: %v", err)
	}
	_ = readCloser(t, resp.Body)

	models, err := adapter.ListModels(context.Background(), config)
	if err != nil || len(models) != 1 || models[0].ID != "llama3" || models[0].OwnedBy != "ollama" {
		t.Fatalf("ListModels = %#v, %v", models, err)
	}
	if _, err := adapter.GenericPost(context.Background(), config, "/v1/custom", []byte(`{}`)); err != nil {
		t.Fatalf("GenericPost: %v", err)
	}
}

func TestOllamaExecutorErrors(t *testing.T) {
	adapter := &OllamaExecutor{}
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusNotFound)
	}))
	defer errSrv.Close()

	_, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m"})
	assertProviderError(t, err, http.StatusNotFound, false)
	_, err = adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: errSrv.URL})
	assertProviderError(t, err, http.StatusNotFound, false)

	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}); err == nil {
		t.Fatal("network failure should surface")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: "://bad"}, &UpstreamRequest{Model: "m"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: "://bad"}); err == nil {
		t.Fatal("invalid URL should fail request construction")
	}
	if _, err := adapter.ChatCompletions(context.Background(), &ProviderConfig{BaseURL: errSrv.URL}, &UpstreamRequest{Model: "m", Extra: map[string]any{"bad": func() {}}}); err == nil {
		t.Fatal("unmarshalable extra should fail body encoding")
	}

	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if models, err := adapter.ListModels(context.Background(), &ProviderConfig{BaseURL: badJSON.URL}); err != nil || len(models) != 0 {
		t.Fatalf("invalid JSON should yield empty models: %#v, %v", models, err)
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: closedServerURL(t)}, "/x", nil); err == nil {
		t.Fatal("GenericPost network failure should surface")
	}
	if _, err := adapter.GenericPost(context.Background(), &ProviderConfig{BaseURL: "://bad"}, "/x", nil); err == nil {
		t.Fatal("GenericPost invalid URL should fail")
	}
}

// ---------------------------------------------------------------------------
// healthcheck.go: lifecycle
// ---------------------------------------------------------------------------

func TestHealthCheckerStartStopAndSnapshot(t *testing.T) {
	srv := healthTestUpstream(t, true)
	hc := NewHealthChecker(
		func() []HealthChannelInfo {
			return []HealthChannelInfo{{ChannelID: "ch1", ProviderType: "openai", BaseURL: srv.URL, Enabled: true}}
		},
		func(string, string) error { return nil },
	)
	hc.SetCheckInterval(5 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		hc.Start(context.Background())
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	hc.Stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Start did not return after Stop")
	}

	states := hc.GetAllStates()
	if states["ch1"] != 0 {
		t.Fatalf("states = %#v", states)
	}
	snapshot := hc.Snapshot()
	if len(snapshot) != 1 || snapshot[0].ChannelID != "ch1" || snapshot[0].LastResult == "" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if failures, result, check := hc.GetChannelState("ch1"); failures != 0 || result != "healthy" || check.IsZero() {
		t.Fatalf("state = (%d, %q, %v)", failures, result, check)
	}
}

func TestHealthCheckerStartContextCancel(t *testing.T) {
	hc := NewHealthChecker(func() []HealthChannelInfo { return nil }, func(string, string) error { return nil })
	hc.SetCheckInterval(5 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		hc.Start(ctx)
		close(done)
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Start did not return after context cancel")
	}
}

func TestHealthCheckerCurrentIntervalFallback(t *testing.T) {
	hc := NewHealthChecker(func() []HealthChannelInfo { return nil }, func(string, string) error { return nil })
	hc.checkInterval = 0
	if got := hc.currentInterval(); got != 5*time.Minute {
		t.Fatalf("currentInterval = %v, want 5m", got)
	}
}

func TestHealthCheckerCheckChannelFailures(t *testing.T) {
	if hc := NewHealthChecker(func() []HealthChannelInfo { return nil }, func(string, string) error { return nil }); hc.checkChannel(HealthChannelInfo{BaseURL: "://bad"}) {
		t.Fatal("invalid URL should be unhealthy")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	hc := NewHealthChecker(func() []HealthChannelInfo { return nil }, func(string, string) error { return nil })
	if hc.checkChannel(HealthChannelInfo{ProviderType: "openai", BaseURL: srv.URL}) {
		t.Fatal("empty model list should be unhealthy")
	}
}

// ---------------------------------------------------------------------------
// retry.go: Snapshot
// ---------------------------------------------------------------------------

func TestCircuitBreakerSnapshot(t *testing.T) {
	cb := NewCircuitBreaker(2, 2*time.Second)
	if state, cd := cb.Snapshot(); state != "closed" || cd != 0 {
		t.Fatalf("closed snapshot = (%q, %d)", state, cd)
	}
	cb.RecordFailure()
	cb.RecordFailure()
	state, cd := cb.Snapshot()
	if state != "open" || cd <= 0 {
		t.Fatalf("open snapshot = (%q, %d)", state, cd)
	}

	cb = NewCircuitBreaker(1, 20*time.Millisecond)
	cb.RecordFailure()
	time.Sleep(40 * time.Millisecond)
	if state, _ := cb.Snapshot(); state != "half-open" {
		t.Fatalf("half-open snapshot = %q", state)
	}
}

// ---------------------------------------------------------------------------
// key_rotator.go: remaining branches
// ---------------------------------------------------------------------------

func TestKeyRotatorSetKeysEmpty(t *testing.T) {
	kr := NewKeyRotator([]string{"a", "b"})
	kr.SetKeys(nil)
	if kr.Count() != 1 {
		t.Fatalf("Count = %d, want 1", kr.Count())
	}
	if got := kr.Next(); got != "" {
		t.Fatalf("Next = %q, want empty placeholder", got)
	}
}

// ---------------------------------------------------------------------------
// penalty.go: remaining decay branches
// ---------------------------------------------------------------------------

func TestPenaltyManagerDecayDeletesEntry(t *testing.T) {
	pm := NewPenaltyManager()
	pm.SetDecayInterval(time.Millisecond)
	pm.RecordRateLimit("k") // penalty 3
	time.Sleep(5 * time.Millisecond)
	if got := pm.GetPenalty("k"); got != 0 {
		t.Fatalf("fully decayed penalty = %d, want 0", got)
	}
}

func TestPenaltyManagerRecordSuccessUnknownKey(t *testing.T) {
	pm := NewPenaltyManager()
	pm.RecordSuccess("missing") // must be a no-op
	if got := pm.GetPenalty("missing"); got != 0 {
		t.Fatalf("penalty = %d", got)
	}
}

func TestCooldownExpiredRemainingAndGetAll(t *testing.T) {
	cm := NewCooldownManager(10 * time.Millisecond)
	defer cm.Stop()
	cm.SetCooldown("k")
	time.Sleep(20 * time.Millisecond)
	if got := cm.GetRemaining("k"); got != 0 {
		t.Fatalf("expired remaining = %v, want 0", got)
	}
	if got := cm.GetRemaining("unknown"); got != 0 {
		t.Fatalf("unknown remaining = %v", got)
	}

	cm.SetCooldown("k2")
	time.Sleep(20 * time.Millisecond)
	if got := cm.GetAll(); len(got) != 0 {
		t.Fatalf("expired entries should be pruned, got %#v", got)
	}

	// Stop is idempotent.
	cm.Stop()
}

// ---------------------------------------------------------------------------
// oauth_refresh.go: remaining branches
// ---------------------------------------------------------------------------

func TestOAuthTokenInfoShouldRefresh(t *testing.T) {
	var nilInfo *OAuthTokenInfo
	if !nilInfo.ShouldRefresh(time.Minute) {
		t.Fatal("nil token should refresh")
	}
	if !(&OAuthTokenInfo{}).ShouldRefresh(time.Minute) {
		t.Fatal("empty access token should refresh")
	}
	if (&OAuthTokenInfo{AccessToken: "a", ExpiresAt: time.Now().Add(time.Hour)}).ShouldRefresh(time.Minute) {
		t.Fatal("valid token should not refresh")
	}
	if !(&OAuthTokenInfo{AccessToken: "a", ExpiresAt: time.Now().Add(-time.Hour)}).ShouldRefresh(time.Minute) {
		t.Fatal("expired token should refresh")
	}
}

func TestOAuthRefresherDefaultsAndTokens(t *testing.T) {
	r := NewOAuthTokenRefresher(0)
	if r.margin != 60*time.Second {
		t.Fatalf("default margin = %v", r.margin)
	}
	if r.GetToken("missing") != nil {
		t.Fatal("unknown channel should have no token")
	}

	r.SetToken("ch", &OAuthTokenInfo{AccessToken: "a", RefreshToken: "rt", ExpiresAt: time.Now().Add(time.Hour)})
	if got := r.GetToken("ch"); got == nil || got.AccessToken != "a" {
		t.Fatalf("GetToken = %#v", got)
	}
	r.RemoveToken("ch")
	if r.GetToken("ch") != nil {
		t.Fatal("RemoveToken should delete the cached token")
	}

	r.SetToken("ch", &OAuthTokenInfo{AccessToken: "a"})
	r.SetToken("ch", nil)
	if r.GetToken("ch") != nil {
		t.Fatal("SetToken(nil) should delete the cached token")
	}
}

func TestOAuthEnsureValidTokenCachedAndMissing(t *testing.T) {
	r := NewOAuthTokenRefresher(time.Minute)
	r.SetToken("ch", &OAuthTokenInfo{AccessToken: "cached", ExpiresAt: time.Now().Add(time.Hour)})
	if got, err := r.EnsureValidToken("ch", "", "", "", ""); err != nil || got != "cached" {
		t.Fatalf("valid cached token = %q, %v", got, err)
	}

	r2 := NewOAuthTokenRefresher(time.Minute)
	if _, err := r2.EnsureValidToken("ch", "", "", "", ""); err == nil {
		t.Fatal("no cache + no refresh token should error")
	}

	// Expired cached token without refresh info falls back to the cached (stale) token.
	r3 := NewOAuthTokenRefresher(time.Minute)
	r3.SetToken("ch", &OAuthTokenInfo{AccessToken: "stale", ExpiresAt: time.Now().Add(-time.Hour)})
	if got, err := r3.EnsureValidToken("ch", "", "", "", ""); err != nil || got != "stale" {
		t.Fatalf("expired cached token = %q, %v", got, err)
	}
}

func TestOAuthRefreshErrorBranches(t *testing.T) {
	r := NewOAuthTokenRefresher(time.Minute)

	// Network error with no cache.
	if _, err := r.EnsureValidToken("ch", "rt", "cid", "secret", closedServerURL(t)); err == nil {
		t.Fatal("network error should surface")
	}
	// Network error with a cached (expired) token → fall back to it.
	r.SetToken("ch", &OAuthTokenInfo{AccessToken: "stale", ExpiresAt: time.Now().Add(-time.Hour)})
	if got, err := r.EnsureValidToken("ch", "rt", "cid", "secret", closedServerURL(t)); err != nil || got != "stale" {
		t.Fatalf("fallback token = %q, %v", got, err)
	}

	// Non-200 response.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusBadRequest)
	}))
	defer srv.Close()
	if _, err := NewOAuthTokenRefresher(time.Minute).EnsureValidToken("ch", "rt", "cid", "", srv.URL); err == nil {
		t.Fatal("non-200 should surface as error")
	}

	// Missing access_token.
	emptyToken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"refresh_token":"rt"}`))
	}))
	defer emptyToken.Close()
	if _, err := NewOAuthTokenRefresher(time.Minute).EnsureValidToken("ch", "rt", "cid", "", emptyToken.URL); err == nil {
		t.Fatal("missing access_token should error")
	}

	// Invalid JSON.
	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("nope"))
	}))
	defer badJSON.Close()
	if _, err := NewOAuthTokenRefresher(time.Minute).EnsureValidToken("ch", "rt", "cid", "", badJSON.URL); err == nil {
		t.Fatal("invalid JSON should error")
	}
}

func TestOAuthRefreshSameRefreshTokenAndClientSecret(t *testing.T) {
	var gotSecret string
	var gotGrant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotGrant = r.Form.Get("grant_type")
		gotSecret = r.Form.Get("client_secret")
		_, _ = w.Write([]byte(`{"access_token":"at","expires_in":3600}`))
	}))
	defer srv.Close()

	persisted := false
	r := NewOAuthTokenRefresher(time.Minute)
	r.SetRefreshTokenPersist(func(channelID, refreshToken string) error {
		persisted = true
		return nil
	})
	got, err := r.EnsureValidToken("ch", "rt", "cid", "sec", srv.URL)
	if err != nil || got != "at" {
		t.Fatalf("EnsureValidToken = %q, %v", got, err)
	}
	if gotGrant != "refresh_token" || gotSecret != "sec" {
		t.Fatalf("form = grant %q secret %q", gotGrant, gotSecret)
	}
	if persisted {
		t.Fatal("unchanged refresh token must not be persisted")
	}
	if tok := r.GetToken("ch"); tok.TokenType != "Bearer" || tok.RefreshToken != "rt" {
		t.Fatalf("cached token = %#v", tok)
	}
}

// TestOAuthRefreshFailedSingleflightWaiter covers the waiting-caller error branch.
func TestOAuthRefreshFailedSingleflightWaiter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		http.Error(w, "denied", http.StatusBadRequest)
	}))
	defer srv.Close()

	r := NewOAuthTokenRefresher(time.Minute)
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = r.EnsureValidToken("ch", "rt", "cid", "", srv.URL)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err == nil {
			t.Fatalf("worker %d expected an error", i)
		}
	}
}

// ---------------------------------------------------------------------------
// persist.go / state_store.go
// ---------------------------------------------------------------------------

func TestStateStoreSaveLoadErrors(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	pm := NewPenaltyManager()
	cm := NewCooldownManager(time.Minute)
	defer cm.Stop()
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := store.SaveAll(pm, cm); err == nil {
		t.Fatal("SaveAll on closed store should error")
	}
	if err := store.LoadAll(pm, cm); err == nil {
		t.Fatal("LoadAll on closed store should error")
	}
}

func TestStateStoreAutoSave(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	pm := NewPenaltyManager()
	pm.RecordRateLimit("k")
	cm := NewCooldownManager(time.Minute)
	defer cm.Stop()
	cm.SetCooldown("k2")

	stop := store.StartAutoSave(pm, cm, 5*time.Millisecond)
	time.Sleep(20 * time.Millisecond) // let the ticker fire at least once
	stop()

	pm2 := NewPenaltyManager()
	cm2 := NewCooldownManager(time.Minute)
	defer cm2.Stop()
	if err := store.LoadAll(pm2, cm2); err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if pm2.GetPenalty("k") == 0 || !cm2.IsOnCooldown("k2") {
		t.Fatal("autosave did not persist state")
	}
}

func TestPenaltyPersistSkipsDecayedEntry(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	pm := NewPenaltyManager()
	pm.SetDecayInterval(time.Millisecond)
	pm.entries["old"] = &PenaltyEntry{Penalty: 1, LastHit: time.Now().Add(-time.Hour), Count: 1}
	if err := pm.PersistToDB(store.db); err != nil {
		t.Fatalf("PersistToDB: %v", err)
	}
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM penalty_state").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("decayed entry should be skipped, got %d rows", count)
	}
}

func TestCooldownPersistSkipsExpiredEntry(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	cm := NewCooldownManager(time.Minute)
	defer cm.Stop()
	cm.entries["expired"] = &CooldownEntry{ExpiresAt: time.Now().Add(-time.Hour), Reason: "x"}
	if err := cm.PersistToDB(store.db); err != nil {
		t.Fatalf("PersistToDB: %v", err)
	}
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM cooldown_state").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expired entry should be skipped, got %d rows", count)
	}
}

func TestPenaltyRestoreSkipsInvalidAndExpired(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = store.db.Exec("INSERT INTO penalty_state (key, penalty, last_hit, count, updated_at) VALUES (?,?,?,?,?)", "bad-ts", 5, "not-a-time", 1, now)
	_, _ = store.db.Exec("INSERT INTO penalty_state (key, penalty, last_hit, count, updated_at) VALUES (?,?,?,?,?)", "expired", 1, time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339), 1, now)
	_, _ = store.db.Exec("INSERT INTO penalty_state (key, penalty, last_hit, count, updated_at) VALUES (?,?,?,?,?)", "valid", 4, now, 2, now)

	pm := NewPenaltyManager()
	if err := pm.RestoreFromDB(store.db); err != nil {
		t.Fatalf("RestoreFromDB: %v", err)
	}
	if got := pm.GetPenalty("valid"); got != 4 {
		t.Fatalf("valid penalty = %d, want 4", got)
	}
	if pm.GetPenalty("bad-ts") != 0 || pm.GetPenalty("expired") != 0 {
		t.Fatal("invalid/expired rows should be skipped")
	}
}

func TestCooldownRestoreSkipsInvalidAndExpired(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()

	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = store.db.Exec("INSERT INTO cooldown_state (key, expires_at, reason, updated_at) VALUES (?,?,?,?)", "bad-ts", "not-a-time", "x", now)
	_, _ = store.db.Exec("INSERT INTO cooldown_state (key, expires_at, reason, updated_at) VALUES (?,?,?,?)", "expired", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "x", now)
	_, _ = store.db.Exec("INSERT INTO cooldown_state (key, expires_at, reason, updated_at) VALUES (?,?,?,?)", "valid", time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "x", now)

	cm := NewCooldownManager(time.Minute)
	defer cm.Stop()
	if err := cm.RestoreFromDB(store.db); err != nil {
		t.Fatalf("RestoreFromDB: %v", err)
	}
	all := cm.GetAll()
	if _, ok := all["valid"]; !ok {
		t.Fatal("valid cooldown row should be restored")
	}
	if _, ok := all["bad-ts"]; ok {
		t.Fatal("invalid cooldown row should be skipped")
	}
	if _, ok := all["expired"]; ok {
		t.Fatal("expired cooldown row should be skipped")
	}
}

func TestPenaltyPersistClearError(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.db.Exec("DROP TABLE penalty_state"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := NewPenaltyManager().PersistToDB(store.db); err == nil {
		t.Fatal("missing table should surface a clear error")
	}
}

func TestPenaltyPersistPrepareError(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.db.Exec("DROP TABLE penalty_state"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := store.db.Exec("CREATE TABLE penalty_state (key TEXT PRIMARY KEY)"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := NewPenaltyManager().PersistToDB(store.db); err == nil {
		t.Fatal("mismatched schema should surface a prepare error")
	}
}

func TestPenaltyPersistExecError(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.db.Exec("DROP TABLE penalty_state"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := store.db.Exec(`CREATE TABLE penalty_state (
		key TEXT PRIMARY KEY,
		penalty INTEGER NOT NULL,
		last_hit TEXT NOT NULL,
		count INTEGER NOT NULL,
		updated_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := store.db.Exec("CREATE UNIQUE INDEX ux_count ON penalty_state(count)"); err != nil {
		t.Fatalf("index: %v", err)
	}
	pm := NewPenaltyManager()
	pm.RecordRateLimit("a")
	pm.RecordRateLimit("b") // both counts are 1 → second insert violates the unique index
	if err := pm.PersistToDB(store.db); err == nil {
		t.Fatal("duplicate count should surface an exec error")
	}
}

func TestRestoreQueryErrors(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	db := store.db
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := NewPenaltyManager().RestoreFromDB(db); err == nil {
		t.Fatal("restore on closed db should error")
	}
	cm := NewCooldownManager(time.Minute)
	defer cm.Stop()
	if err := cm.RestoreFromDB(db); err == nil {
		t.Fatal("restore on closed db should error")
	}
	if err := NewPenaltyManager().PersistToDB(db); err == nil {
		t.Fatal("persist on closed db should error")
	}
	if err := cm.PersistToDB(db); err == nil {
		t.Fatal("persist on closed db should error")
	}
}

func TestPenaltyRestoreScanError(t *testing.T) {
	store, err := NewStateStore(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("NewStateStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.db.Exec("DROP TABLE penalty_state"); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := store.db.Exec("CREATE TABLE penalty_state (key TEXT, penalty TEXT, last_hit TEXT, count TEXT)"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := store.db.Exec("INSERT INTO penalty_state VALUES ('k','not-int','2024-01-01T00:00:00Z','also-not-int')"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := NewPenaltyManager().RestoreFromDB(store.db); err == nil {
		t.Fatal("non-integer column values should surface a scan error")
	}
}

func TestNewStateStoreMkdirError(t *testing.T) {
	// A regular file used as a parent directory must fail MkdirAll.
	dir := t.TempDir()
	filePath := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if _, err := NewStateStore(filepath.Join(filePath, "state.db")); err == nil {
		t.Fatal("MkdirAll over a regular file should fail")
	}
}
