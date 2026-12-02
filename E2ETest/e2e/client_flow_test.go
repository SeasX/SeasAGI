package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// startClient 启动客户端无头网关（真实 Wails 二进制，仅跳过 UI），并返回配套假上游。
func startClient(t *testing.T) (*harness.ClientEnv, *harness.FakeUpstream) {
	t.Helper()
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnv(t, up.URL())
	harness.StartClient(t, env)
	return env, up
}

// TestClientHeadlessModels 无头网关以显式令牌对外提供 /v1/models，模型来自本地配置。
func TestClientHeadlessModels(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnv(t, up.URL())
	harness.StartClient(t, env)

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodGet, "/v1/models", nil, env.Token)
	if resp.Status != http.StatusOK {
		t.Fatalf("GET /v1/models: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "gpt-4o-mini") {
		t.Fatalf("/v1/models 未包含配置模型: %s", resp.Raw)
	}
}

// TestClientHeadlessForwards 客户端网关把 OpenAI 兼容请求转发到配置的上游，并透传响应。
func TestClientHeadlessForwards(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	env, up := startClient(t)
	up.SetContent("pong-client")

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, env.Token)
	if resp.Status != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "pong-client") {
		t.Fatalf("响应未来自假上游: %s", resp.Raw)
	}

	captures := up.ChatCaptures()
	if len(captures) == 0 {
		t.Fatal("假上游未收到任何业务请求")
	}
	last := captures[len(captures)-1]
	if last.Path != "/v1/chat/completions" {
		t.Fatalf("上游路径 = %q，期望 /v1/chat/completions", last.Path)
	}
	if !strings.Contains(last.Body, `"model":"gpt-4o-mini"`) {
		t.Fatalf("上游请求体未携带模型: %s", last.Body)
	}
}

// TestClientHeadlessStreamPassesThrough 客户端流式透传 SSE。
func TestClientHeadlessStreamPassesThrough(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	env, up := startClient(t)
	up.SetContent("pong-client-stream")

	gw := harness.NewClient(env.GatewayURL)
	resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, env.Token)
	if resp.Status != http.StatusOK {
		t.Fatalf("流式转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "pong-client-stream") {
		t.Fatalf("流式响应缺少内容块: %s", resp.Raw)
	}
	if !strings.Contains(resp.Raw, "[DONE]") {
		t.Fatalf("流式响应缺少 [DONE]: %s", resp.Raw)
	}
}

// TestClientHeadlessRejectsInvalidToken 无令牌/错误令牌一律 401，且不触达上游。
func TestClientHeadlessRejectsInvalidToken(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := harness.NewClientEnv(t, up.URL())
	harness.StartClient(t, env)

	gw := harness.NewClient(env.GatewayURL)
	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"missing", ""},
		{"wrong", "definitely-not-the-token"},
	} {
		resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", body, tc.token)
		if resp.Status != http.StatusUnauthorized {
			t.Fatalf("%s 令牌: 期望 401 实际 %d: %s", tc.name, resp.Status, resp.Raw)
		}
	}
	if got := up.ChatCount(); got != 0 {
		t.Fatalf("鉴权失败时上游仍收到 %d 次业务请求（必须 fail-closed）", got)
	}
}
