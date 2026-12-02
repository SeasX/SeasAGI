package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// communityEnv 启动社区版双进程（platform-api + relay-gateway）并注入本地通道。
// 社区版 relay 从 ~/.seasagi/relay-channels.json 读取上游，因此必须先行落盘再启动。
func communityEnv(t *testing.T, upstreamURL string) *harness.Env {
	t.Helper()
	env := harness.NewCommunityEnv(t)
	harness.SeedCommunityRelayChannel(t, env, upstreamURL)
	harness.Start(t, env)
	return env
}

// TestCommunitySmoke 冒烟：双进程就绪 → 注册 201 → 登录 200 → 用户资料与管理员面可用。
func TestCommunitySmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)

	const email, password = "community-smoke@example.com", "community-password-123"
	api.Register(t, email, password)

	login := api.Login(t, email, password)
	if login == "" {
		t.Fatal("登录未返回 access_token")
	}

	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, login)
	if profile.Status != http.StatusOK {
		t.Fatalf("GET /user/profile: 期望 200 实际 %d: %s", profile.Status, profile.Raw)
	}
	if profile.String("email") != email {
		t.Fatalf("profile email 不匹配: 期望 %s 实际 %q (raw: %s)", email, profile.String("email"), profile.Raw)
	}

	// 管理面：Bearer ADMIN_SECRET 可列出用户，且能看到刚注册的邮箱。
	admin := api.DoJSON(t, http.MethodGet, "/api/v1/admin/users", nil, env.AdminSecret)
	if admin.Status != http.StatusOK {
		t.Fatalf("GET /admin/users: 期望 200 实际 %d: %s", admin.Status, admin.Raw)
	}
	if !strings.Contains(admin.Raw, email) {
		t.Fatalf("管理员用户列表未包含 %s: %s", email, admin.Raw)
	}

	// 数据面：/ops/channels 返回本地注入的通道（凭据不得出现）。
	relay := harness.NewClient(env.RelayURL)
	ops := relay.DoJSON(t, http.MethodGet, "/ops/channels", nil, env.AdminSecret)
	if ops.Status != http.StatusOK {
		t.Fatalf("GET /ops/channels: 期望 200 实际 %d: %s", ops.Status, ops.Raw)
	}
	if !strings.Contains(ops.Raw, "e2e_community") {
		t.Fatalf("/ops/channels 未包含注入通道: %s", ops.Raw)
	}
	if strings.Contains(ops.Raw, "e2e-upstream-key") {
		t.Fatalf("/ops/channels 泄露了上游 API Key: %s", ops.Raw)
	}
}

// TestCommunityRelayForwards 控制面签发的用户 JWT 在数据面被校验通过，请求被转发到真实上游。
func TestCommunityRelayForwards(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetContent("pong-community")
	env := communityEnv(t, up.URL())

	api := harness.NewClient(env.PlatformURL)
	token := api.Register(t, "relay-forward@example.com", "relay-password-123")

	relay := harness.NewClient(env.RelayURL)
	resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, token)
	if resp.Status != http.StatusOK {
		t.Fatalf("POST /relay/chat/completions: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if !strings.Contains(resp.Raw, "pong-community") {
		t.Fatalf("响应未来自假上游: %s", resp.Raw)
	}

	captures := up.ChatCaptures()
	if len(captures) != 1 {
		t.Fatalf("假上游收到 %d 次业务请求，期望 1 次", len(captures))
	}
	if captures[0].Path != "/v1/chat/completions" {
		t.Fatalf("上游路径 = %q，期望 /v1/chat/completions", captures[0].Path)
	}
	if captures[0].Authorization != "Bearer e2e-upstream-key" {
		t.Fatalf("上游 Authorization = %q，期望注入的通道 Key", captures[0].Authorization)
	}
	if !strings.Contains(captures[0].Body, `"model":"gpt-4o-mini"`) {
		t.Fatalf("上游请求体未携带模型: %s", captures[0].Body)
	}
}

// TestCommunityRelayStreamPassthrough SSE 分块原样透传，含 [DONE] 终止标记。
func TestCommunityRelayStreamPassthrough(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetContent("pong-stream")
	env := communityEnv(t, up.URL())

	api := harness.NewClient(env.PlatformURL)
	token := api.Register(t, "relay-stream@example.com", "relay-password-123")

	relay := harness.NewClient(env.RelayURL)
	resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"stream":   true,
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, token)
	if resp.Status != http.StatusOK {
		t.Fatalf("流式转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(strings.ToLower(ct), "text/event-stream") {
		t.Fatalf("Content-Type = %q，期望 text/event-stream", ct)
	}
	if !strings.Contains(resp.Raw, "pong-stream") {
		t.Fatalf("流式响应缺少内容块: %s", resp.Raw)
	}
	if !strings.Contains(resp.Raw, "[DONE]") {
		t.Fatalf("流式响应缺少 [DONE] 终止标记: %s", resp.Raw)
	}
}

// TestCommunityRelayFailsClosedOnInvalidToken 无令牌/伪造令牌一律 401，且不触达上游。
func TestCommunityRelayFailsClosedOnInvalidToken(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	relay := harness.NewClient(env.RelayURL)

	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"missing", ""},
		{"forged", "not-a-valid-jwt"},
	} {
		resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, tc.token)
		if resp.Status != http.StatusUnauthorized {
			t.Fatalf("%s 令牌: 期望 401 实际 %d: %s", tc.name, resp.Status, resp.Raw)
		}
	}
	if got := up.ChatCount(); got != 0 {
		t.Fatalf("鉴权失败时上游仍收到 %d 次业务请求（必须 fail-closed）", got)
	}
}

// TestCommunityUsageIngestIdempotent 内部用量上报：令牌鉴权 + 同一 request_id 幂等。
func TestCommunityUsageIngestIdempotent(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)

	event := map[string]any{
		"request_id":    "req-e2e-idempotent",
		"user_id":       "user-e2e",
		"channel_id":    "e2e_community",
		"model":         "gpt-4o-mini",
		"input_tokens":  10,
		"output_tokens": 5,
		"status_code":   200,
	}

	// 未携带内部令牌：必须拒绝。
	if resp := api.DoJSON(t, http.MethodPost, "/api/v1/internal/usage", event, ""); resp.Status != http.StatusUnauthorized {
		t.Fatalf("无内部令牌: 期望 401 实际 %d: %s", resp.Status, resp.Raw)
	}

	first := api.DoJSON(t, http.MethodPost, "/api/v1/internal/usage", event, env.InternalToken)
	if first.Status != http.StatusOK {
		t.Fatalf("首次上报: 期望 200 实际 %d: %s", first.Status, first.Raw)
	}
	second := api.DoJSON(t, http.MethodPost, "/api/v1/internal/usage", event, env.InternalToken)
	if second.Status != http.StatusOK {
		t.Fatalf("重复上报: 期望 200 实际 %d: %s", second.Status, second.Raw)
	}
	if !strings.Contains(second.Raw, `"duplicates":1`) {
		t.Fatalf("同一 request_id 重复上报未被判重: %s", second.Raw)
	}
}
