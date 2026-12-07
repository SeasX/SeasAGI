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

// withNodeSecret temporarily sets the node shared secret and restores it after the test, avoiding polluting global state.
func withNodeSecret(t *testing.T, secret string) {
	t.Helper()
	prev := currentNodeSecret()
	SetNodeSecret(secret)
	t.Cleanup(func() { SetNodeSecret(prev) })
}

// signNodeRequest builds the ts/sig headers for a request per the A-side node protocol (identical to verifyNodeSignature).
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

	// Valid signature
	req := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(req, secret, body)
	if !verifyNodeSignature(req, body) {
		t.Fatal("valid signature must verify")
	}

	// Secret not configured: fails directly
	withNodeSecret(t, "")
	if verifyNodeSignature(req, body) {
		t.Fatal("no secret configured must fail verification")
	}
	withNodeSecret(t, secret)

	// Missing timestamp/signature header
	bare := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	if verifyNodeSignature(bare, body) {
		t.Fatal("missing ts/sig headers must fail")
	}

	// Invalid timestamp
	bad := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	bad.Header.Set(nodeHeaderTs, "not-a-number")
	bad.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(bad, body) {
		t.Fatal("unparseable timestamp must fail")
	}

	// Expired timestamp (outside the TTL window)
	expired := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	old := strconv.FormatInt(time.Now().Add(-nodeSigTTL-time.Minute).Unix(), 10)
	expired.Header.Set(nodeHeaderTs, old)
	expired.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(expired, body) {
		t.Fatal("stale timestamp must fail")
	}

	// Future timestamp (outside the reverse window)
	future := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", nil)
	ahead := strconv.FormatInt(time.Now().Add(nodeSigTTL+time.Minute).Unix(), 10)
	future.Header.Set(nodeHeaderTs, ahead)
	future.Header.Set(nodeHeaderSig, "x")
	if verifyNodeSignature(future, body) {
		t.Fatal("future timestamp must fail")
	}

	// Signature mismatch
	mismatch := httptest.NewRequest(http.MethodPost, "/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(mismatch, "another-secret", body)
	if verifyNodeSignature(mismatch, body) {
		t.Fatal("signature computed with a different secret must fail")
	}
}

// TestNodeProxyRejectsInvalidSignature: unsigned or wrongly signed requests must get 401 and must not enter the local forwarding chain.
func TestNodeProxyRejectsInvalidSignature(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "node-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))
	withNodeSecret(t, "node-secret")

	// No signature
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

// TestNodeProxyForwardsSignedRequest: a properly signed node request reuses the local forwarding chain and passes through the upstream response.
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

// TestNodeProxyEmptyPathDefaultsToChat: the /node root path forwards to /v1/chat/completions by default.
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
