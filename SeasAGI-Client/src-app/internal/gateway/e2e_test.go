package gateway

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TM-19: E2E crypto units — seal/open round trip, tamper evidence,
// replay claims, framed response round trip, attestation format.

func TestE2ESealOpenRoundTrip(t *testing.T) {
	privB64, pubB64, err := GenerateNodeE2EKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	SetNodeE2EPrivateKey(privB64)
	t.Cleanup(func() { SetNodeE2EPrivateKey("") })
	if NodeE2EPublicKey() != pubB64 {
		t.Fatal("public key does not match installed private key")
	}

	body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"secret prompt"}],"max_tokens":500}`)
	envBytes, respKey, reqID, err := sealE2ERequest(pubB64, "grt_1", body)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(envBytes, []byte("secret prompt")) {
		t.Fatal("envelope leaks plaintext")
	}
	var env e2eEnvelope
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatal(err)
	}
	if env.Model != "test-model" || env.MaxTokens != 500 || env.Req != reqID {
		t.Fatalf("envelope metadata wrong: %+v", env)
	}

	priv := currentNodeE2EPrivateKey()
	_, plain, openRespKey, err := openE2ERequest(priv, envBytes, "grt_1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, body) {
		t.Fatalf("round trip mismatch: %s", plain)
	}
	if !bytes.Equal(openRespKey, respKey) {
		t.Fatal("both sides must derive the same response key")
	}

	// Wrong grant id -> AAD mismatch -> open must fail.
	if _, _, _, err := openE2ERequest(priv, envBytes, "grt_other"); err == nil {
		t.Fatal("open with wrong grant id must fail")
	}
}

func TestE2ESealTamperDetected(t *testing.T) {
	privB64, pubB64, _ := GenerateNodeE2EKeyPair()
	SetNodeE2EPrivateKey(privB64)
	t.Cleanup(func() { SetNodeE2EPrivateKey("") })
	envBytes, _, _, err := sealE2ERequest(pubB64, "grt_1", []byte(`{"model":"m","messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	var env e2eEnvelope
	_ = json.Unmarshal(envBytes, &env)
	ct, _ := base64.StdEncoding.DecodeString(env.CT)
	ct[0] ^= 0xFF
	env.CT = base64.StdEncoding.EncodeToString(ct)
	tampered, _ := json.Marshal(env)
	if _, _, _, err := openE2ERequest(currentNodeE2EPrivateKey(), tampered, "grt_1"); err == nil {
		t.Fatal("tampered ciphertext must fail authentication")
	}
}

func TestE2EReplayClaim(t *testing.T) {
	id := "e2e_replay_probe_1"
	if !claimE2ERequest(id) {
		t.Fatal("first claim must succeed")
	}
	if claimE2ERequest(id) {
		t.Fatal("second claim of the same request id must be rejected as replay")
	}
	if claimE2ERequest("") {
		t.Fatal("empty request id must be rejected")
	}
}

type bufferResponseWriter struct {
	header http.Header
	buf    bytes.Buffer
	status int
}

func (w *bufferResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}
func (w *bufferResponseWriter) WriteHeader(code int) { w.status = code }
func (w *bufferResponseWriter) Write(p []byte) (int, error) {
	return w.buf.Write(p)
}

func TestE2EFramedResponseRoundTrip(t *testing.T) {
	privB64, pubB64, _ := GenerateNodeE2EKeyPair()
	SetNodeE2EPrivateKey(privB64)
	t.Cleanup(func() { SetNodeE2EPrivateKey("") })

	// One seal/open pair: A keeps aRespKey, B derives bRespKey.
	envBytes, aRespKey, reqID, err := sealE2ERequest(pubB64, "grt_9", []byte(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _, bRespKey, err := openE2ERequest(currentNodeE2EPrivateKey(), envBytes, "grt_9")
	if err != nil {
		t.Fatal(err)
	}

	payload := strings.Repeat("streamed completion chunk ", 4000) // > 32KB: multiple frames
	bw := &bufferResponseWriter{}
	enc := newE2EEncryptWriter(bw, bRespKey, "grt_9", reqID)
	if _, err := io.WriteString(enc, payload); err != nil {
		t.Fatal(err)
	}
	enc.SetAttestation("attestation-value")
	enc.Finish()

	wire := bw.buf.Bytes()
	if bytes.Contains(wire, []byte("streamed completion chunk")) {
		t.Fatal("framed wire bytes leak plaintext")
	}
	dec := newE2EDecryptReader(io.NopCloser(bytes.NewReader(wire)), aRespKey, "grt_9", reqID)
	got, err := io.ReadAll(dec)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("framed round trip mismatch (%d vs %d bytes)", len(got), len(payload))
	}

	// A wrong response key must fail authentication, not yield garbage.
	_, wrongKey, _, _ := sealE2ERequest(pubB64, "grt_9", []byte(`{"model":"m"}`))
	dec2 := newE2EDecryptReader(io.NopCloser(bytes.NewReader(wire)), wrongKey, "grt_9", reqID)
	if _, err := io.ReadAll(dec2); err == nil {
		t.Fatal("decryption with the wrong key must fail")
	}
}

// TestE2EAttestationGoldenVector pins the canonical attestation
// form shared with the enterprise relay: any drift in field order,
// separators or encoding breaks this test on one side or the other.
func TestE2EAttestationGoldenVector(t *testing.T) {
	got := buildUsageAttestation("node-secret", usageAttestation{
		RequestID: "req-1", GrantID: "grt_1", InputTokens: 111, OutputTokens: 222, Ts: 1700000000,
	})
	parts := strings.Split(got, ".")
	if len(parts) != 2 {
		t.Fatalf("attestation shape wrong: %q", got)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var decoded usageAttestation
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.RequestID != "req-1" || decoded.GrantID != "grt_1" || decoded.InputTokens != 111 || decoded.OutputTokens != 222 || decoded.Ts != 1700000000 {
		t.Fatalf("attestation payload drifted: %+v", decoded)
	}
	mac := hmac.New(sha256.New, []byte("node-secret"))
	mac.Write([]byte("req-1\ngrt_1\n111\n222\n1700000000"))
	if parts[1] != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("attestation MAC does not match the canonical form")
	}
}
