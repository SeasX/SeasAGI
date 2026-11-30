package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

// withNodeSecret 临时设置节点共享密钥，测试结束后还原，避免污染全局状态。
func withNodeSecret(t *testing.T, secret string) {
	t.Helper()
	prev := currentNodeSecret()
	SetNodeSecret(secret)
	t.Cleanup(func() { SetNodeSecret(prev) })
}

// signNodeRequest 按 A-side 节点协议为请求构造 ts/sig 头（与 verifyNodeSignature 完全一致）。
func signNodeRequest(req *http.Request, secret string, body []byte) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("\n"))
	mac.Write([]byte(req.URL.Path))
	mac.Write([]byte("\n"))
	mac.Write([]byte(hex.EncodeToString(sum[:])))
	req.Header.Set(nodeHeaderTs, ts)
	req.Header.Set(nodeHeaderSig, hex.EncodeToString(mac.Sum(nil)))
}

func TestNodeSecretLifecycle(t *testing.T) {
	withNodeSecret(t, "")
	if NodeSecretConfigured() {
		t.Fatal("empty secret must report not configured")
	}
	if currentNodeSecret() != "" {
		t.Fatal("empty secret must be empty")
	}

	withNodeSecret(t, "node-shared-secret")
	if !NodeSecretConfigured() {
		t.Fatal("non-empty secret must report configured")
	}
	if currentNodeSecret() != "node-shared-secret" {
		t.Fatalf("currentNodeSecret = %q", currentNodeSecret())
	}
}

func TestFormatForPath(t *testing.T) {
	cases := []struct {
		path string
		want protocol.Format
	}{
		{"/v1/messages", protocol.FormatAnthropic},
		{"/v1/messages?x=1", protocol.FormatAnthropic},
		{"/v1/responses", protocol.FormatOpenAIResponses},
		{"/v1beta/models/gemini:generateContent", protocol.FormatGemini},
		{"/v1/chat/completions", protocol.FormatOpenAIChat},
		{"", protocol.FormatOpenAIChat},
	}
	for _, tc := range cases {
		if got := formatForPath(tc.path); got != tc.want {
			t.Errorf("formatForPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestVerifyNodeSignature(t *testing.T) {
	const secret = "verify-secret"
	withNodeSecret(t, secret)
	body := []byte(`{"model":"m"}`)

	// 合法签名
	req := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(req, secret, body)
	if !verifyNodeSignature(req, body) {
		t.Fatal("valid signature must verify")
	}

	// 密钥未配置：直接失败
	withNodeSecret(t, "")
	if verifyNodeSignature(req, body) {
		t.Fatal("no secret configured must fail verification")
	}
	withNodeSecret(t, secret)

	// 缺少时间戳/签名头
	bare := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	if verifyNodeSignature(bare, body) {
		t.Fatal("missing ts/sig headers must fail")
	}

	// 非法时间戳
	bad := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	bad.Header.Set(nodeHeaderTs, "not-a-number")
	bad.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(bad, body) {
		t.Fatal("unparseable timestamp must fail")
	}

	// 过期时间戳（超出 TTL 窗口）
	expired := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	old := strconv.FormatInt(time.Now().Add(-nodeSigTTL-time.Minute).Unix(), 10)
	expired.Header.Set(nodeHeaderTs, old)
	expired.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(expired, body) {
		t.Fatal("stale timestamp must fail")
	}

	// 未来时间戳（超出反向窗口）
	future := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	ahead := strconv.FormatInt(time.Now().Add(nodeSigTTL+time.Minute).Unix(), 10)
	future.Header.Set(nodeHeaderTs, ahead)
	future.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(future, body) {
		t.Fatal("future timestamp must fail")
	}

	// 签名不匹配
	mismatch := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(mismatch, "another-secret", body)
	if verifyNodeSignature(mismatch, body) {
		t.Fatal("signature computed with a different secret must fail")
	}
}

// TestNodeProxyRejectsInvalidSignature：未签名或签名错误的请求必须 401，不得进入本地转发链。
func TestNodeProxyRejectsInvalidSignature(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "node-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))
	withNodeSecret(t, "node-secret")

	// 无签名
	req := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(`{"model":"test-model","messages":[]}`))
	rec1 := httptest.NewRecorder()
	svc.NodeProxy(rec1, req)
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("missing signature: got %d, want 401", rec1.Code)
	}
	rec.mu.Lock()
	hits := len(rec.bodies)
	rec.mu.Unlock()
	if hits != 0 {
		t.Fatal("unsigned node request must not reach upstream")
	}
}

// TestNodeProxyForwardsSignedRequest：合法签名的节点请求复用本地转发链并透传上游响应。
func TestNodeProxyForwardsSignedRequest(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "node-forwarded")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, map[string]any{
		"rtk_enabled":     false,
		"caveman_enabled": false,
	}))
	const secret = "node-secret"
	withNodeSecret(t, secret)

	body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"hi-node"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(req, secret, body)
	rec1 := httptest.NewRecorder()
	svc.NodeProxy(rec1, req)

	if rec1.Code != http.StatusOK {
		t.Fatalf("signed node request: got %d body=%s", rec1.Code, rec1.Body.String())
	}
	if !strings.Contains(rec1.Body.String(), "node-forwarded") {
		t.Fatalf("response should pass through upstream, got %s", rec1.Body.String())
	}
	sent := rec.last(t)
	if sent.Model != integrationModel {
		t.Fatalf("upstream model = %q, want %q", sent.Model, integrationModel)
	}
}

// TestNodeProxyEmptyPathDefaultsToChat：/node 根路径默认转发到 /v1/chat/completions。
func TestNodeProxyEmptyPathDefaultsToChat(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "node-root")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, map[string]any{
		"rtk_enabled":     false,
		"caveman_enabled": false,
	}))
	const secret = "node-secret"
	withNodeSecret(t, secret)

	body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"root"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/node", strings.NewReader(string(body)))
	signNodeRequest(req, secret, body)
	rec1 := httptest.NewRecorder()
	svc.NodeProxy(rec1, req)

	if rec1.Code != http.StatusOK {
		t.Fatalf("node root path: got %d body=%s", rec1.Code, rec1.Body.String())
	}
	if sent := rec.last(t); sent.Model != integrationModel {
		t.Fatalf("empty path must default to chat completions, got %q", sent.Model)
	}
}
