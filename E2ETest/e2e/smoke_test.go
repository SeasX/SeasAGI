// Package e2e holds end-to-end black-box cases for the SeasAGI client and community server:
// build and launch the real platform-api / relay-gateway / client gateway processes and drive/assert only through public HTTP contracts.
package e2e

import (
	"net/http"
	"testing"

	"seasagi/e2etest/harness"
)

// TestSmokePlatformAndRelay smoke path: both processes ready → register → login → access a protected endpoint with the token.
// Covers the minimal loop for contract C1 (register/login return dual tokens) and for JWT issuance/verification with the same key on both sides.
func TestSmokePlatformAndRelay(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	env := harness.NewCommunityEnv(t)
	// Start returning means both /healthz are 200; cleanup stops relay first and platform last.
	_, relay := harness.Start(t, env)

	api := harness.NewClient(env.PlatformURL)

	// C1: registration returns dual tokens.
	const email, password = "smoke-seller@example.com", "smoke-password-123"
	registerToken := api.Register(t, email, password)

	// C1: login returns dual tokens. JWT iat has second precision, so two tokens issued within the same second may be byte-identical,
	// so byte differences are not compared; instead it verifies that the registration token and the login token each authenticate independently.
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

	// Protected endpoint loop: the JWT is issued by platform and verified by platform middleware.
	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, loginToken)
	if profile.Status != http.StatusOK {
		t.Fatalf("GET /user/profile: 期望 200 实际 %d: %s", profile.Status, profile.Raw)
	}
	if profile.String("email") != email {
		t.Fatalf("profile email 不匹配: 期望 %s 实际 %q (raw: %s)", email, profile.String("email"), profile.Raw)
	}

	// End-to-end connectivity smoke: relay /healthz is reachable (Start already probed it; this proves the data plane is alive explicitly).
	relayClient := harness.NewClient(relay.URL)
	hz := relayClient.DoJSON(t, http.MethodGet, "/healthz", nil, "")
	if hz.Status != http.StatusOK {
		t.Fatalf("relay /healthz: 期望 200 实际 %d: %s", hz.Status, hz.Raw)
	}
}
