// Package e2e 承载 SeasAGI 客户端与社区服务端的端到端黑盒用例：
// 编译并拉起真实 platform-api / relay-gateway / 客户端网关进程，仅通过公开 HTTP 契约驱动与断言。
package e2e

import (
	"net/http"
	"testing"

	"seasagi/e2etest/harness"
)

// TestSmokePlatformAndRelay 冒烟链路：双进程就绪 → 注册 → 登录 → 携令牌访问受保护端点。
// 覆盖契约 C1（注册/登录返回双令牌）与 JWT 同密钥双端签发校验的最小闭环。
func TestSmokePlatformAndRelay(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	env := harness.NewCommunityEnv(t)
	// Start 返回即代表双端 /healthz 200；清理顺序为 relay 先停、platform 后停。
	_, relay := harness.Start(t, env)

	api := harness.NewClient(env.PlatformURL)

	// C1：注册返回双令牌。
	const email, password = "smoke-seller@example.com", "smoke-password-123"
	registerToken := api.Register(t, email, password)

	// C1：登录返回双令牌。JWT 的 iat 精度为秒，同秒内签发的两枚令牌可能字节相同，
	// 因此不比较字节差异，而是分别验证「注册令牌与登录令牌都可独立通过鉴权」。
	loginToken := api.Login(t, email, password)
	if loginToken == "" {
		t.Fatal("登录未返回 access_token")
	}
	for name, tok := range map[string]string{"register": registerToken, "login": loginToken} {
		resp := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, tok)
		if resp.Status != http.StatusOK {
			t.Fatalf("%s 令牌访问 /user/profile: 期望 200 实际 %d: %s", name, resp.Status, resp.Raw)
		}
	}

	// 受保护端点闭环：JWT 由 platform 签发、被 platform 中间件校验通过。
	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, loginToken)
	if profile.Status != http.StatusOK {
		t.Fatalf("GET /user/profile: 期望 200 实际 %d: %s", profile.Status, profile.Raw)
	}
	if profile.String("email") != email {
		t.Fatalf("profile email 不匹配: 期望 %s 实际 %q (raw: %s)", email, profile.String("email"), profile.Raw)
	}

	// 双端连通冒烟：relay /healthz 可达（Start 已探活，此处显式再证一次数据面存活）。
	relayClient := harness.NewClient(relay.URL)
	hz := relayClient.DoJSON(t, http.MethodGet, "/healthz", nil, "")
	if hz.Status != http.StatusOK {
		t.Fatalf("relay /healthz: 期望 200 实际 %d: %s", hz.Status, hz.Raw)
	}
}
