package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

// TM-19 interop: buyer gateway -> fake relay -> seller NodeProxy ->
// local upstream, with end-to-end encryption on. The relay's view
// of the wire must contain no plaintext on either leg, the buyer
// must recover the exact completion, the seller's upstream must
// receive the exact prompt, and the terminal attestation frame must
// verify against the node secret with the real usage numbers.

const (
	e2ePromptMarker     = "BUYER-PROMPT-MARKER-7f3a"
	e2eCompletionMarker = "SELLER-COMPLETION-MARKER-9c1b"
	e2eGrantID          = "grt_e2e_interop"
	e2eRelayRequestID   = "relay-req-interop-1"
)

type e2eWireCapture struct {
	mu           sync.Mutex
	requestBody  []byte
	responseBody []byte
}

func TestE2EInteropBuyerRelaySeller(t *testing.T) {
	// Seller upstream: records the raw body, returns usage 42/24.
	var upstreamBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		upstreamBody = raw
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-x","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":24,"total_tokens":66}}`, e2eCompletionMarker)
	}))
	defer upstream.Close()

	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))

	// Seller node identity: shared secret + E2E keypair.
	withNodeSecret(t, "node-secret")
	privB64, pubB64, err := GenerateNodeE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	SetNodeE2EPrivateKey(privB64)
	t.Cleanup(func() { SetNodeE2EPrivateKey("") })

	// Buyer side: the platform says this grant's node is sealable.
	svc.e2eInfoMu.Lock()
	if svc.e2eInfoCache == nil {
		svc.e2eInfoCache = map[string]*cachedE2EInfo{}
	}
	svc.e2eInfoCache[e2eGrantID] = &cachedE2EInfo{
		info: &grantE2EInfo{Available: true, Required: false, PubKey: pubB64, NodeID: "nd_e2e"},
		at:   time.Now(),
	}
	svc.e2eInfoMu.Unlock()

	wire := &e2eWireCapture{}

	// Fake relay: record the sealed request, sign + forward it to
	// the seller's NodeProxy in-process (the same bytes the real
	// relay would put on the wire), record the sealed response,
	// hand it back to the buyer.
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		wire.mu.Lock()
		wire.requestBody = raw
		wire.mu.Unlock()
		if r.Header.Get(e2eHeader) != "1" {
			t.Errorf("relay expected the E2E marker header")
		}

		nodeReq, _ := http.NewRequest(http.MethodPost, "http://node.local/node/v1/chat/completions", strings.NewReader(string(raw)))
		nodeReq.Header.Set("Content-Type", "application/json")
		nodeReq.Header.Set("X-Grant-Id", e2eGrantID)
		nodeReq.Header.Set(nodeHeaderModel, "test-model")
		nodeReq.Header.Set(e2eHeader, "1")
		nodeReq.Header.Set(nodeHeaderRequestID, e2eRelayRequestID)
		signNodeRequest(nodeReq, "node-secret", raw)

		rec := httptest.NewRecorder()
		svc.NodeProxy(rec, nodeReq)
		respBody := rec.Body.Bytes()
		wire.mu.Lock()
		wire.responseBody = respBody
		wire.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-seasagi-e2e")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(respBody)
	}))
	defer relay.Close()

	plainBody := []byte(`{"model":"test-model","messages":[{"role":"user","content":"` + e2ePromptMarker + `"}]}`)
	resp, err := svc.forwardViaGrant(context.Background(), relay.URL, e2eGrantID, protocol.FormatOpenAIChat, "", "/v1/chat/completions", plainBody)
	if err != nil {
		t.Fatalf("forwardViaGrant: %v", err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("reading decrypted response: %v", err)
	}

	// Buyer recovered the exact completion.
	if !strings.Contains(string(got), e2eCompletionMarker) {
		t.Fatalf("buyer did not recover the completion: %s", got)
	}
	// The relay never saw plaintext on either leg.
	if bytes.Contains(wire.requestBody, []byte(e2ePromptMarker)) {
		t.Fatal("relay saw the plaintext prompt")
	}
	if !bytes.Contains(wire.requestBody, []byte(`"e2e":1`)) {
		t.Fatal("relay did not receive an envelope")
	}
	if bytes.Contains(wire.responseBody, []byte(e2eCompletionMarker)) {
		t.Fatal("relay saw the plaintext completion")
	}
	// Seller upstream received the exact prompt (decrypted on B).
	if !strings.Contains(string(upstreamBody), e2ePromptMarker) {
		t.Fatalf("seller upstream did not receive the prompt: %s", upstreamBody)
	}
	// Terminal attestation verifies with real usage (42 in / 24 out).
	attest := extractAttestForTest(t, wire.responseBody)
	verifyAttestForTest(t, attest)
}

func extractAttestForTest(t *testing.T, framed []byte) string {
	t.Helper()
	for _, line := range strings.Split(string(framed), "\n") {
		var frame struct {
			Attest string `json:"attest"`
		}
		if json.Unmarshal([]byte(line), &frame) == nil && frame.Attest != "" {
			return frame.Attest
		}
	}
	t.Fatal("no attestation frame in the sealed response")
	return ""
}

func verifyAttestForTest(t *testing.T, value string) {
	t.Helper()
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		t.Fatalf("attestation shape: %q", value)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var a usageAttestation
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if a.RequestID != e2eRelayRequestID || a.GrantID != e2eGrantID {
		t.Fatalf("attestation binding wrong: %+v", a)
	}
	if a.InputTokens != 42 || a.OutputTokens != 24 {
		t.Fatalf("attestation must carry the real usage 42/24, got %d/%d", a.InputTokens, a.OutputTokens)
	}
	mac := hmac.New(sha256.New, []byte("node-secret"))
	mac.Write([]byte(fmt.Sprintf("%s\n%s\n%d\n%d\n%d", a.RequestID, a.GrantID, a.InputTokens, a.OutputTokens, a.Ts)))
	if parts[1] != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("attestation MAC invalid")
	}
	if delta := time.Now().Unix() - a.Ts; delta < 0 || delta > 60 {
		t.Fatalf("attestation timestamp off by %ds", delta)
	}
}
