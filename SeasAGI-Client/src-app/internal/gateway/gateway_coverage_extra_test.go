package gateway

// 本文件为「请求处理与转发」相关文件的补充单元测试：
// 覆盖 handler.go / forward.go / fusion.go 中纯函数级、可直接构造的分支，
// 复杂的端到端分支见 gateway_chat_extra_test.go 与 gateway_modal_extra_test.go。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// stubChannelKeyProvider 替换包级密钥读取函数，测试结束后还原。
func stubChannelKeyProvider(t *testing.T, fn func(string) (string, error)) {
	t.Helper()
	orig := channelKeyProvider
	channelKeyProvider = fn
	t.Cleanup(func() { channelKeyProvider = orig })
}

func TestEndpointHelpersCoverage(t *testing.T) {
	// endpointsForModalities：覆盖 image / tts / stt / chat 全部模态分支
	mods := []string{"chat", "embeddings", "image", "tts", "stt", "rerank", "unknown"}
	eps := endpointsForModalities(mods)
	for _, want := range []string{
		"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1beta",
		"/v1/embeddings", "/v1/images/generations", "/v1/audio/speech",
		"/v1/audio/transcriptions", "/v1/rerank",
	} {
		if !containsString(eps, want) {
			t.Fatalf("endpoints missing %s: %v", want, eps)
		}
	}

	// appendUnique：已存在时不重复追加，新值追加
	list := []string{"a"}
	if got := appendUnique(list, "a"); len(got) != 1 {
		t.Fatalf("appendUnique duplicate should not grow: %v", got)
	}
	if got := appendUnique(list, "b"); len(got) != 2 || got[1] != "b" {
		t.Fatalf("appendUnique new value: %v", got)
	}

	// containsString 命中与未命中
	if !containsString([]string{"x", "y"}, "y") || containsString([]string{"x"}, "z") {
		t.Fatal("containsString mismatch")
	}
}

func TestHandleListModelsDefaultEndpointAndMismatch(t *testing.T) {
	upstream := newJSONUpstream(t, `{}`)
	// 无 supported_modalities 的通道：模型 endpoint 为空时回退到 /v1/chat/completions
	ch := modalChannel("bare", upstream.URL, nil, []string{"bare-model"})
	svc := newChannelGateway(t, []map[string]any{ch}, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	rec := httptest.NewRecorder()
	svc.handleListModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/v1/chat/completions") {
		t.Fatalf("default endpoint missing: %s", rec.Body.String())
	}

	// 端点过滤不匹配：模型被跳过
	req = httptest.NewRequest(http.MethodGet, "/v1/models?endpoint=/v1/rerank", nil)
	req.Header.Set("Authorization", "Bearer "+integrationAccessToken)
	rec = httptest.NewRecorder()
	svc.handleListModels(rec, req)
	if strings.Contains(rec.Body.String(), "bare-model") {
		t.Fatalf("model should be filtered out: %s", rec.Body.String())
	}
}

func TestInjectDebugKeys(t *testing.T) {
	steps := []logs.RouteStep{{ChannelID: "c1", UpstreamModel: "m1", Status: "success"}}
	intent := &routing.IntentContext{TaskType: "chat"}

	out := injectDebugKeys([]byte(`{"id":"chatcmpl-1"}`), steps, intent)
	text := string(out)
	if !strings.Contains(text, "_combo_steps") || !strings.Contains(text, "_intent") {
		t.Fatalf("debug keys not injected: %s", text)
	}

	// 非法 JSON 原样返回
	raw := []byte(`not-json`)
	if got := injectDebugKeys(raw, steps, intent); string(got) != string(raw) {
		t.Fatalf("invalid json should pass through: %s", got)
	}

	// 无链路/无 intent 时不注入额外字段
	out = injectDebugKeys([]byte(`{"id":"x"}`), nil, nil)
	if strings.Contains(string(out), "_combo_steps") || strings.Contains(string(out), "_intent") {
		t.Fatalf("unexpected debug keys: %s", out)
	}
}

func TestMessagesWithReasoningPlaceholder(t *testing.T) {
	if got := messagesWithReasoningPlaceholder(nil); got != nil {
		t.Fatalf("nil messages should stay nil: %v", got)
	}

	original := []map[string]any{
		{"role": "user", "content": "hi"},
		{"role": "assistant", "content": ""},
	}
	got := messagesWithReasoningPlaceholder(original)
	if _, ok := original[1]["reasoning_content"]; ok {
		t.Fatal("original last message must not be polluted")
	}
	if _, ok := got[1]["reasoning_content"]; !ok {
		t.Fatal("copy should carry reasoning_content placeholder")
	}

	// 末条不是 assistant 时不注入，但也不能 panic
	userLast := []map[string]any{{"role": "user", "content": "hi"}}
	_ = messagesWithReasoningPlaceholder(userLast)
}

func TestFlattenMessagesContent(t *testing.T) {
	cases := []struct {
		name string
		in   []map[string]any
		want any
	}{
		{"no content", []map[string]any{{"role": "user"}}, nil},
		{"string content", []map[string]any{{"content": "already"}}, "already"},
		{"empty array", []map[string]any{{"content": []any{}}}, []any{}},
		{"all text", []map[string]any{{"content": []any{
			map[string]any{"type": "text", "text": "a"},
			map[string]any{"type": "text", "text": "b"},
		}}}, "a\nb"},
		{"has non-text", []map[string]any{{"content": []any{
			map[string]any{"type": "text", "text": "a"},
			map[string]any{"type": "image", "url": "u"},
		}}}, nil},
		{"non-map block", []map[string]any{{"content": []any{"x"}}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := flattenMessagesContent(tc.in)
			got := out[0]["content"]
			if _, isArray := got.([]any); isArray {
				// 未折叠的数组保持原样
				if _, ok := tc.want.([]any); ok {
					return
				}
				// image 分支保持数组不变
				if tc.name == "has non-text" {
					return
				}
			}
			if tc.want != nil && got != tc.want {
				t.Fatalf("content = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestStatusFromProviderError(t *testing.T) {
	cases := []struct {
		err  *providers.ProviderError
		want int
	}{
		{nil, http.StatusBadGateway},
		{&providers.ProviderError{StatusCode: http.StatusTeapot}, http.StatusTeapot},
		{&providers.ProviderError{Type: "configuration_error"}, http.StatusBadRequest},
		{&providers.ProviderError{Type: "network_error"}, http.StatusBadGateway},
		{&providers.ProviderError{Type: "other"}, http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := statusFromProviderError(tc.err); got != tc.want {
			t.Fatalf("statusFromProviderError(%+v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestCircuitBreakerCounts(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&providers.ProviderError{StatusCode: 0}, true},
		{&providers.ProviderError{StatusCode: 500}, true},
		{&providers.ProviderError{StatusCode: 503}, true},
		{&providers.ProviderError{StatusCode: 429}, false},
		{&providers.ProviderError{StatusCode: 401}, false},
		{errors.New("boom"), true},
	}
	for _, tc := range cases {
		if got := circuitBreakerCounts(tc.err); got != tc.want {
			t.Fatalf("circuitBreakerCounts(%+v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestChannelNeedsCredential(t *testing.T) {
	if !channelNeedsCredential(config.Channel{OAuthRefreshToken: "r", OAuthTokenURL: "u"}) {
		t.Fatal("oauth channel needs credential")
	}
	if !channelNeedsCredential(config.Channel{ProviderSpecificConfig: map[string]string{"auth_type": "apikey"}}) {
		t.Fatal("auth_type=apikey needs credential")
	}
	if !channelNeedsCredential(config.Channel{ProviderSpecificConfig: map[string]string{"auth_type": "web-cookie"}}) {
		t.Fatal("auth_type=web-cookie needs credential")
	}
	if channelNeedsCredential(config.Channel{}) {
		t.Fatal("plain channel should not require credential")
	}
	if channelNeedsCredential(config.Channel{ProviderSpecificConfig: map[string]string{"auth_type": "none"}}) {
		t.Fatal("auth_type=none should not require credential")
	}
}

func TestProviderConfigForChannelBranches(t *testing.T) {
	svc := newChannelGateway(t, nil, nil)

	// byok + APIKey：直接使用
	cfg, err := svc.providerConfigForChannel(config.Channel{ChannelID: "c1", ChannelType: "byok", APIKey: "k"})
	if err != nil || cfg.APIKey != "k" {
		t.Fatalf("byok key: cfg=%+v err=%v", cfg, err)
	}

	// custom + keychain 成功
	stubChannelKeyProvider(t, func(string) (string, error) { return "from-keychain", nil })
	cfg, err = svc.providerConfigForChannel(config.Channel{ChannelID: "c2", ChannelType: "custom"})
	if err != nil || cfg.APIKey != "from-keychain" {
		t.Fatalf("keychain success: cfg=%+v err=%v", cfg, err)
	}

	// custom + 需要凭证但读取失败：返回配置错误
	stubChannelKeyProvider(t, func(string) (string, error) { return "", errors.New("keychain down") })
	_, err = svc.providerConfigForChannel(config.Channel{
		ChannelID:              "c3",
		ChannelType:            "custom",
		ProviderSpecificConfig: map[string]string{"auth_type": "apikey"},
	})
	if err == nil {
		t.Fatal("expected configuration error when credential is required")
	}

	// custom + noauth 通道读取失败：容忍并继续
	cfg, err = svc.providerConfigForChannel(config.Channel{ChannelID: "c4", ChannelType: "custom"})
	if err != nil || cfg.APIKey != "" {
		t.Fatalf("noauth should tolerate missing key: cfg=%+v err=%v", cfg, err)
	}

	// OAuth 刷新：使用进程内假 token 端点
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"oauth-access","expires_in":3600,"token_type":"Bearer"}`)
	}))
	t.Cleanup(tokenSrv.Close)
	cfg, err = svc.providerConfigForChannel(config.Channel{
		ChannelID:         "c5",
		ChannelType:       "byok",
		OAuthRefreshToken: "refresh",
		OAuthTokenURL:     tokenSrv.URL,
	})
	if err != nil || cfg.APIKey != "oauth-access" {
		t.Fatalf("oauth refresh: cfg=%+v err=%v", cfg, err)
	}
}

func TestGrantClientLazyInit(t *testing.T) {
	s := &Service{}
	c1 := s.grantClient()
	c2 := s.grantClient()
	if c1 == nil || c1 != c2 {
		t.Fatal("grantClient should lazily initialize a stable client")
	}
}

func TestGrantRelayPath(t *testing.T) {
	cases := []struct {
		format protocol.Format
		path   string
		want   string
	}{
		{protocol.FormatAnthropic, "/v1/messages", "/relay/messages"},
		{protocol.FormatOpenAIResponses, "/v1/responses", "/relay/responses"},
		{protocol.FormatGemini, "/v1beta/models/m:generateContent", "/relay/gemini/v1beta/models/m:generateContent"},
		{protocol.FormatGemini, "", "/relay/gemini"},
		{protocol.FormatOpenAIChat, "/v1/chat/completions", "/relay/chat/completions"},
	}
	for _, tc := range cases {
		if got := grantRelayPath(tc.format, tc.path); got != tc.want {
			t.Fatalf("grantRelayPath(%q,%q) = %q, want %q", tc.format, tc.path, got, tc.want)
		}
	}
}

func TestReqHeaderValue(t *testing.T) {
	if got := reqHeaderValue(context.Background(), "x-test"); got != "" {
		t.Fatalf("no header in context should be empty, got %q", got)
	}
	h := http.Header{}
	h.Set("anthropic-version", "2023-06-01")
	ctx := context.WithValue(context.Background(), grantHeaderCtxKey{}, h)
	if got := reqHeaderValue(ctx, "anthropic-version"); got != "2023-06-01" {
		t.Fatalf("header passthrough = %q", got)
	}
}

func TestForwardViaGrantDirect(t *testing.T) {
	type captured struct {
		model    string
		header   http.Header
		grantID  string
		upstream string
	}
	var got captured
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.header = r.Header.Clone()
		got.grantID = r.Header.Get("X-Grant-Id")
		got.upstream = r.Header.Get("X-Upstream-Model")
		got.model = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(relay.Close)

	svc := newChannelGateway(t, nil, nil)
	h := http.Header{}
	h.Set("anthropic-version", "2023-06-01")
	ctx := context.WithValue(context.Background(), grantHeaderCtxKey{}, h)

	resp, err := svc.forwardViaGrant(ctx, relay.URL, "g1", protocol.FormatOpenAIChat, "up-model", "/v1/chat/completions", []byte(`{"model":"orig","messages":[]}`))
	if err != nil {
		t.Fatalf("forwardViaGrant: %v", err)
	}
	resp.Body.Close()

	if !strings.Contains(got.model, `"model":"up-model"`) {
		t.Fatalf("upstream model rewrite failed: %s", got.model)
	}
	if got.grantID != "g1" || got.upstream != "up-model" {
		t.Fatalf("headers = %s / %s", got.grantID, got.upstream)
	}
	if got.header.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("protocol header not passed through: %v", got.header)
	}
	if !strings.HasPrefix(got.header.Get("Authorization"), "Bearer") {
		t.Fatalf("authorization header missing: %q", got.header.Get("Authorization"))
	}
}

func TestForwardViaGrantErrors(t *testing.T) {
	svc := newChannelGateway(t, nil, nil)

	// 非法 relay URL -> NewRequest 失败
	if _, err := svc.forwardViaGrant(context.Background(), "http://[::1", "g", protocol.FormatOpenAIChat, "", "", nil); err == nil {
		t.Fatal("expected request construction error")
	}

	// 连接失败 -> client.Do 错误
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	if _, err := svc.forwardViaGrant(context.Background(), deadURL, "g", protocol.FormatOpenAIChat, "", "", nil); err == nil {
		t.Fatal("expected network error")
	}

	// relay 返回 4xx 结构化错误 -> grantRelayError
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"error":"quota exhausted","code":"grant_exhausted"}`)
	}))
	t.Cleanup(relay.Close)
	_, err := svc.forwardViaGrant(context.Background(), relay.URL, "g", protocol.FormatOpenAIChat, "", "", nil)
	var relErr *grantRelayError
	if !errors.As(err, &relErr) {
		t.Fatalf("expected grantRelayError, got %v", err)
	}
	if relErr.StatusCode != http.StatusPaymentRequired || relErr.Code != "grant_exhausted" {
		t.Fatalf("relay error = %+v", relErr)
	}
}

func TestRouteSummaryHelpers(t *testing.T) {
	if got := summarizeRoutePlan(nil); got != "" {
		t.Fatalf("empty plan summary = %q", got)
	}
	plan := []routing.PlanStep{
		{Channel: config.Channel{ChannelID: "c1"}, UpstreamModel: "m1"},
		{Channel: config.Channel{ChannelID: "c2"}, UpstreamModel: "m2"},
	}
	if got := summarizeRoutePlan(plan); got != "c1:m1 -> c2:m2" {
		t.Fatalf("plan summary = %q", got)
	}

	if got := summarizeAttemptTrace(nil); got != "" {
		t.Fatalf("empty attempt trace = %q", got)
	}
	attempts := []logs.RouteStep{
		{ChannelID: "c1", UpstreamModel: "m1", Status: "success", StepRole: "primary"},
		{ChannelID: "c2", UpstreamModel: "m2", Status: "failure", Error: "boom"},
	}
	got := summarizeAttemptTrace(attempts)
	if !strings.Contains(got, "primary") || !strings.Contains(got, "boom") {
		t.Fatalf("attempt trace missing fields: %s", got)
	}
}

func TestPenaltyHelpers(t *testing.T) {
	svc := &Service{penaltyMgr: providers.NewPenaltyManager()}
	step := routing.PlanStep{Channel: config.Channel{ChannelID: "c1"}, UpstreamModel: "m1"}
	svc.recordPenaltyRateLimit(step)
	if svc.penaltyMgr.GetPenalty(svc.penaltyKey(step)) <= 0 {
		t.Fatal("rate limit should record a penalty")
	}

	// 单元素列表直接返回
	single := []routing.PlanStep{step}
	if got := svc.sortCandidatesByPenalty(single); len(got) != 1 {
		t.Fatalf("single candidate should pass through: %v", got)
	}
}

func TestFusionStepKeyAndExtractAssistantText(t *testing.T) {
	if fusionStepKey("c", "m") != "c\x00m" {
		t.Fatal("fusionStepKey format mismatch")
	}

	if text, ok := extractAssistantText([]byte(`{"choices":[{"message":{"content":"hello"}}]}`)); !ok || text != "hello" {
		t.Fatalf("extract valid failed: %q %v", text, ok)
	}
	if _, ok := extractAssistantText([]byte(`not-json`)); ok {
		t.Fatal("invalid json should fail")
	}
	if _, ok := extractAssistantText([]byte(`{"choices":[]}`)); ok {
		t.Fatal("empty choices should fail")
	}
	if _, ok := extractAssistantText([]byte(`{"choices":[{"message":{"content":""}}]}`)); ok {
		t.Fatal("empty content should fail")
	}
}

func TestEstimateMessagesTokens(t *testing.T) {
	msgs := []map[string]any{{"role": "user", "content": strings.Repeat("hello ", 50)}}
	if got := estimateMessagesTokens(msgs); got <= 0 {
		t.Fatalf("expected positive token estimate, got %d", got)
	}
	// 不可序列化的值 -> 返回 0
	bad := []map[string]any{{"role": "user", "content": make(chan int)}}
	if got := estimateMessagesTokens(bad); got != 0 {
		t.Fatalf("unserializable messages should return 0, got %d", got)
	}
}

func TestFusionExecutorExecuteBranches(t *testing.T) {
	// 未解析的通道/模型
	exec := &fusionStepExecutor{svc: &Service{}, steps: map[string]routing.PlanStep{}}
	if _, err := exec.Execute(context.Background(), "m", "c", nil); err == nil {
		t.Fatal("unresolved step should error")
	}

	// 通道配置错误
	stubChannelKeyProvider(t, func(string) (string, error) { return "", errors.New("no key") })
	step := routing.PlanStep{Channel: config.Channel{
		ChannelID:              "c1",
		ChannelType:            "custom",
		ProviderSpecificConfig: map[string]string{"auth_type": "apikey"},
	}, UpstreamModel: "m1"}
	exec = &fusionStepExecutor{svc: &Service{}, steps: map[string]routing.PlanStep{fusionStepKey("c1", "m1"): step}}
	if _, err := exec.Execute(context.Background(), "m1", "c1", nil); err == nil {
		t.Fatal("provider config error should propagate")
	}

	// 成功：假上游返回 assistant 文本
	upstream := newJSONUpstream(t, `{"choices":[{"message":{"content":"panel-text"}}]}`)
	svc := newChannelGateway(t, nil, nil)
	step = routing.PlanStep{Channel: config.Channel{
		ChannelID: "c2", ChannelType: "byok", ProviderType: "openai", BaseURL: upstream.URL,
	}, UpstreamModel: "m2"}
	exec = &fusionStepExecutor{svc: svc, steps: map[string]routing.PlanStep{fusionStepKey("c2", "m2"): step}}
	text, err := exec.Execute(context.Background(), "m2", "c2", nil)
	if err != nil || text != "panel-text" {
		t.Fatalf("execute success = %q err=%v", text, err)
	}

	// 空响应 -> 错误
	empty := newJSONUpstream(t, `{"choices":[]}`)
	step = routing.PlanStep{Channel: config.Channel{
		ChannelID: "c3", ChannelType: "byok", ProviderType: "openai", BaseURL: empty.URL,
	}, UpstreamModel: "m3"}
	exec = &fusionStepExecutor{svc: svc, steps: map[string]routing.PlanStep{fusionStepKey("c3", "m3"): step}}
	if _, err := exec.Execute(context.Background(), "m3", "c3", nil); err == nil {
		t.Fatal("empty response should error")
	}
}

func TestExecuteFusionPanelLimitAndDedup(t *testing.T) {
	upstream := newJSONUpstream(t, `{"choices":[{"message":{"content":"answer"}}]}`)
	svc := newChannelGateway(t, nil, nil)

	// 超过 maxFusionPanelSize 时截断到 8 个面板
	plan := make([]routing.PlanStep, 0, maxFusionPanelSize+2)
	for i := 0; i < maxFusionPanelSize+2; i++ {
		plan = append(plan, routing.PlanStep{
			Channel:       config.Channel{ChannelID: "ch" + string(rune('a'+i)), ChannelType: "byok", ProviderType: "openai", BaseURL: upstream.URL},
			UpstreamModel: "m" + string(rune('a'+i)),
		})
	}
	text, steps, err := svc.executeFusion(context.Background(), plan, config.ModelCombo{}, nil)
	if err != nil || text == "" {
		t.Fatalf("panel limit fusion: text=%q err=%v", text, err)
	}
	if len(steps) != maxFusionPanelSize {
		t.Fatalf("expected %d panel steps, got %d", maxFusionPanelSize, len(steps))
	}

	// 相同通道+模型去重
	dup := []routing.PlanStep{
		{Channel: config.Channel{ChannelID: "c", ChannelType: "byok", ProviderType: "openai", BaseURL: upstream.URL}, UpstreamModel: "m"},
		{Channel: config.Channel{ChannelID: "c", ChannelType: "byok", ProviderType: "openai", BaseURL: upstream.URL}, UpstreamModel: "m"},
	}
	_, steps, err = svc.executeFusion(context.Background(), dup, config.ModelCombo{}, nil)
	if err != nil || len(steps) != 1 {
		t.Fatalf("dedup fusion: steps=%d err=%v", len(steps), err)
	}
}

func TestExecuteFusionNoEligiblePanel(t *testing.T) {
	svc := newChannelGateway(t, nil, nil)
	plan := []routing.PlanStep{
		{Channel: config.Channel{ChannelID: "grant://g1", Source: "market_grant"}, UpstreamModel: "m"},
	}
	if _, _, err := svc.executeFusion(context.Background(), plan, config.ModelCombo{}, nil); err == nil {
		t.Fatal("market grant only plan has no eligible panel")
	}
}
