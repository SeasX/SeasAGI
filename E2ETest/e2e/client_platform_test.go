package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// TestClientPlatformLinkage client ↔ community platform linkage:
// the headless control endpoint proxies platform login/profile/usage/free channels with an isolated token, verifying the real cross-process contract.
func TestClientPlatformLinkage(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	serverEnv := harness.NewCommunityEnv(t)
	harness.SeedCommunityRelayChannel(t, serverEnv, up.URL())
	harness.Start(t, serverEnv)

	api := harness.NewClient(serverEnv.PlatformURL)
	const email, password = "client-link@example.com", "client-password-123"
	api.Register(t, email, password)

	clientEnv := harness.NewClientEnvWithConfig(t, map[string]any{
		"platform_api_base_url": serverEnv.PlatformURL + "/api/v1",
	}, []map[string]any{
		harness.ClientChannel("e2e_client_upstream", up.URL(), "gpt-4o-mini"),
	})
	harness.StartClient(t, clientEnv)
	ctrl := harness.NewClient(clientEnv.ControlURL)

	// The control endpoint must authenticate: no token is always 401.
	if resp := ctrl.DoJSON(t, http.MethodGet, "/platform/profile", nil, ""); resp.Status != http.StatusUnauthorized {
		t.Fatalf("无令牌访问控制接口: 期望 401 实际 %d: %s", resp.Status, resp.Raw)
	}

	// Login (wrong password → 401; correct password → 200).
	if bad := ctrl.DoJSON(t, http.MethodPost, "/platform/login", map[string]string{
		"email": email, "password": "wrong-password-123",
	}, clientEnv.Token); bad.Status != http.StatusUnauthorized {
		t.Fatalf("错误密码登录: 期望 401 实际 %d: %s", bad.Status, bad.Raw)
	}
	login := ctrl.DoJSON(t, http.MethodPost, "/platform/login", map[string]string{
		"email": email, "password": password,
	}, clientEnv.Token)
	if login.Status != http.StatusOK {
		t.Fatalf("平台登录: 期望 200 实际 %d: %s", login.Status, login.Raw)
	}

	// Profile proxy: the platform-issued token works and the email matches.
	profile := ctrl.DoJSON(t, http.MethodGet, "/platform/profile", nil, clientEnv.Token)
	if profile.Status != http.StatusOK {
		t.Fatalf("平台资料: 期望 200 实际 %d: %s", profile.Status, profile.Raw)
	}
	if profile.String("email") != email {
		t.Fatalf("资料邮箱不匹配: 期望 %s 实际 %q", email, profile.String("email"))
	}

	// Usage proxy: after login the platform usage can be read (0 for a new user).
	usage := ctrl.DoJSON(t, http.MethodGet, "/platform/usage", nil, clientEnv.Token)
	if usage.Status != http.StatusOK {
		t.Fatalf("平台用量: 期望 200 实际 %d: %s", usage.Status, usage.Raw)
	}

	// Free channel proxy: returns the community platform's built-in seed list.
	free := ctrl.DoJSON(t, http.MethodGet, "/platform/free-channels", nil, clientEnv.Token)
	if free.Status != http.StatusOK {
		t.Fatalf("免费通道: 期望 200 实际 %d: %s", free.Status, free.Raw)
	}
	if !strings.Contains(free.Raw, "opencode") {
		t.Fatalf("免费通道列表未包含内置种子: %s", free.Raw)
	}

	// Gateway forwarding still works: a platform login does not affect the local data plane.
	gw := harness.NewClient(clientEnv.GatewayURL)
	if resp := gw.DoJSON(t, http.MethodPost, "/v1/chat/completions", map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}, clientEnv.Token); resp.Status != http.StatusOK {
		t.Fatalf("联动场景下网关转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
}
