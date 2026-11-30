package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// resetEnvelope clears the cached platform public key before and after a test.
func resetEnvelope(t *testing.T) {
	t.Helper()
	resetEnvelopeCache()
	t.Cleanup(resetEnvelopeCache)
}

// newPlatformEnvelopeKey generates a platform X25519 key pair and returns its base64 public key.
func newPlatformEnvelopeKey(t *testing.T) (*ecdh.PrivateKey, string) {
	t.Helper()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate platform key: %v", err)
	}
	return priv, base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
}

func envelopePubServer(t *testing.T, publicKeyJSON string) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/crypto/envelope" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(publicKeyJSON))
	}))
	t.Cleanup(ts.Close)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)
	return ts, &hits
}

func TestClientEnvelopeKey_Cached(t *testing.T) {
	k1, err := clientEnvelopeKey()
	if err != nil {
		t.Fatalf("clientEnvelopeKey() error: %v", err)
	}
	k2, err := clientEnvelopeKey()
	if err != nil {
		t.Fatalf("clientEnvelopeKey() error: %v", err)
	}
	if k1 != k2 {
		t.Fatal("expected the envelope key to be generated once and cached")
	}
}

func TestFetchEnvelopePubKey_SuccessAndCache(t *testing.T) {
	resetEnvelope(t)
	priv, pubB64 := newPlatformEnvelopeKey(t)
	_, hits := envelopePubServer(t, `{"data":{"public_key":"`+pubB64+`"}}`)

	got, err := fetchEnvelopePubKey()
	if err != nil {
		t.Fatalf("fetchEnvelopePubKey() error: %v", err)
	}
	if string(got) != string(priv.PublicKey().Bytes()) {
		t.Fatal("returned public key does not match the platform key")
	}
	if _, err := fetchEnvelopePubKey(); err != nil {
		t.Fatalf("second fetch error: %v", err)
	}
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("expected the public key to be cached (1 hit), got %d", n)
	}
}

func TestFetchEnvelopePubKey_ServerError(t *testing.T) {
	resetEnvelope(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(ts.Close)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)

	if _, err := fetchEnvelopePubKey(); err == nil {
		t.Fatal("expected error for 503 response")
	}
}

func TestFetchEnvelopePubKey_InvalidJSON(t *testing.T) {
	resetEnvelope(t)
	envelopePubServer(t, `not-json`)
	if _, err := fetchEnvelopePubKey(); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestFetchEnvelopePubKey_InvalidBase64(t *testing.T) {
	resetEnvelope(t)
	envelopePubServer(t, `{"data":{"public_key":"!!not-base64!!"}}`)
	if _, err := fetchEnvelopePubKey(); err == nil {
		t.Fatal("expected error for invalid base64")
	}
}

func TestFetchEnvelopePubKey_EmptyKey(t *testing.T) {
	resetEnvelope(t)
	envelopePubServer(t, `{"data":{"public_key":""}}`)
	if _, err := fetchEnvelopePubKey(); err == nil {
		t.Fatal("expected error for empty public key")
	}
}

func TestFetchEnvelopePubKey_NetworkError(t *testing.T) {
	resetEnvelope(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)
	if _, err := fetchEnvelopePubKey(); err == nil {
		t.Fatal("expected network error")
	}
}

func TestResetEnvelopeCache_Clears(t *testing.T) {
	resetEnvelope(t)
	_, pubB64 := newPlatformEnvelopeKey(t)
	envelopePubServer(t, `{"data":{"public_key":"`+pubB64+`"}}`)
	if _, err := fetchEnvelopePubKey(); err != nil {
		t.Fatalf("fetch error: %v", err)
	}
	resetEnvelopeCache()
	envelopePubMu.Lock()
	n := len(envelopePub)
	envelopePubMu.Unlock()
	if n != 0 {
		t.Fatal("expected cache cleared")
	}
}

func TestEncryptPlatformBody_Success(t *testing.T) {
	resetEnvelope(t)
	platformPriv, pubB64 := newPlatformEnvelopeKey(t)
	envelopePubServer(t, `{"data":{"public_key":"`+pubB64+`"}}`)

	plaintext := []byte(`{"hello":"world"}`)
	cipherB64, clientPubB64, ok := encryptPlatformBody(plaintext)
	if !ok {
		t.Fatal("expected encryption to succeed")
	}
	clientPubRaw, err := base64.StdEncoding.DecodeString(clientPubB64)
	if err != nil {
		t.Fatalf("decode client pub: %v", err)
	}
	clientPub, err := ecdh.X25519().NewPublicKey(clientPubRaw)
	if err != nil {
		t.Fatalf("parse client pub: %v", err)
	}
	blob, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	shared, err := platformPriv.ECDH(clientPub)
	if err != nil {
		t.Fatalf("platform ECDH: %v", err)
	}
	key, err := hkdf.Key(sha256.New, shared, nil, envelopeInfo, 32)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	nonce, sealed := blob[:gcm.NonceSize()], blob[gcm.NonceSize():]
	decrypted, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(decrypted) != string(plaintext) {
		t.Fatalf("round-trip mismatch: %q", decrypted)
	}
}

func TestEncryptPlatformBody_RejectsEmptyAndOversized(t *testing.T) {
	if _, _, ok := encryptPlatformBody(nil); ok {
		t.Fatal("expected empty body to be rejected")
	}
	if _, _, ok := encryptPlatformBody(make([]byte, envelopeMaxBodySize+1)); ok {
		t.Fatal("expected oversized body to be rejected")
	}
}

func TestEncryptPlatformBody_FetchFailure(t *testing.T) {
	resetEnvelope(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(ts.Close)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)

	if _, _, ok := encryptPlatformBody([]byte("x")); ok {
		t.Fatal("expected encryption to fail when the public key cannot be fetched")
	}
}

func TestEncryptPlatformBody_InvalidPublicKey(t *testing.T) {
	resetEnvelope(t)
	envelopePubServer(t, `{"data":{"public_key":"`+base64.StdEncoding.EncodeToString([]byte{1, 2, 3})+`"}}`)
	if _, _, ok := encryptPlatformBody([]byte("x")); ok {
		t.Fatal("expected encryption to fail for an invalid public key")
	}
}

func TestEncryptPlatformBody_LowOrderPoint(t *testing.T) {
	resetEnvelope(t)
	// An all-zero 32-byte X25519 public key is a low-order point; ECDH must fail.
	zero := make([]byte, 32)
	envelopePubServer(t, `{"data":{"public_key":"`+base64.StdEncoding.EncodeToString(zero)+`"}}`)
	if _, _, ok := encryptPlatformBody([]byte("x")); ok {
		t.Fatal("expected encryption to fail for a low-order public key")
	}
}

// envelopeRequestServer serves a valid platform public key at /crypto/envelope and delegates other
// paths to handler, decrypting envelopes so tests can assert on the plaintext.
func envelopeRequestServer(t *testing.T, platformPriv *ecdh.PrivateKey, pubB64 string, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/crypto/envelope" {
			_, _ = w.Write([]byte(`{"data":{"public_key":"` + pubB64 + `"}}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)
	return ts
}

// decryptEnvelope decrypts the client's envelope body using the platform private key.
func decryptEnvelope(t *testing.T, platformPriv *ecdh.PrivateKey, cipherB64, clientPubB64 string) string {
	t.Helper()
	clientPubRaw, err := base64.StdEncoding.DecodeString(clientPubB64)
	if err != nil {
		t.Fatalf("decode client pub: %v", err)
	}
	clientPub, err := ecdh.X25519().NewPublicKey(clientPubRaw)
	if err != nil {
		t.Fatalf("parse client pub: %v", err)
	}
	blob, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	shared, err := platformPriv.ECDH(clientPub)
	if err != nil {
		t.Fatalf("platform ECDH: %v", err)
	}
	key, err := hkdf.Key(sha256.New, shared, nil, envelopeInfo, 32)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce, sealed := blob[:gcm.NonceSize()], blob[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("decrypt envelope: %v", err)
	}
	return string(plaintext)
}

func TestDoPlatformRequest_EnvelopeRoundTrip(t *testing.T) {
	resetEnvelope(t)
	platformPriv, pubB64 := newPlatformEnvelopeKey(t)
	body := []byte(`{"name":"combo"}`)
	envelopeRequestServer(t, platformPriv, pubB64, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/combos" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get(envelopeHeader); got != "v1" {
			t.Errorf("expected envelope header, got %q", got)
		}
		raw := make([]byte, 0)
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			raw = append(raw, buf[:n]...)
			if err != nil {
				break
			}
		}
		got := decryptEnvelope(t, platformPriv, strings.TrimSpace(string(raw)), r.Header.Get(envelopeClientPub))
		if got != string(body) {
			t.Errorf("decrypted body = %q, want %q", got, body)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	status, respBody, err := newLoggedInService("tok").DoPlatformRequest(http.MethodPost, "/combos", body)
	if err != nil {
		t.Fatalf("DoPlatformRequest() error: %v", err)
	}
	if status != http.StatusOK || string(respBody) != `{"ok":true}` {
		t.Fatalf("unexpected response %d %q", status, respBody)
	}
}

func TestDoPlatformRequest_EnvelopeRejectedRetriesPlaintext(t *testing.T) {
	resetEnvelope(t)
	platformPriv, pubB64 := newPlatformEnvelopeKey(t)
	body := []byte(`{"name":"combo"}`)
	var calls int32
	envelopeRequestServer(t, platformPriv, pubB64, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			if r.Header.Get(envelopeHeader) == "" {
				t.Error("expected first attempt to be enveloped")
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get(envelopeHeader) != "" {
			t.Error("expected retry to be plaintext")
		}
		raw := make([]byte, 0)
		buf := make([]byte, 4096)
		for {
			m, err := r.Body.Read(buf)
			raw = append(raw, buf[:m]...)
			if err != nil {
				break
			}
		}
		if string(raw) != string(body) {
			t.Errorf("retry body = %q, want %q", raw, body)
		}
		_, _ = w.Write([]byte(`{"retried":true}`))
	})

	status, respBody, err := newLoggedInService("tok").DoPlatformRequest(http.MethodPost, "/combos", body)
	if err != nil {
		t.Fatalf("DoPlatformRequest() error: %v", err)
	}
	if status != http.StatusOK || string(respBody) != `{"retried":true}` {
		t.Fatalf("unexpected response %d %q", status, respBody)
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("expected 2 attempts, got %d", n)
	}
}

func TestDoPlatformRequest_PlaintextBadRequestNoRetry(t *testing.T) {
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad"}`))
	}))
	status, body, err := newLoggedInService("tok").DoPlatformRequest(http.MethodGet, "/usage", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != http.StatusBadRequest || string(body) != `{"error":"bad"}` {
		t.Fatalf("unexpected response %d %q", status, body)
	}
}

func TestDoPlatformRequest_NotLoggedIn(t *testing.T) {
	_, _, err := (&Service{}).DoPlatformRequest(http.MethodGet, "/usage", nil)
	if err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}
}

func TestDoPlatformRequest_InvalidPath(t *testing.T) {
	_, _, err := newLoggedInService("tok").DoPlatformRequest(http.MethodGet, "usage", nil)
	if err == nil || err.Error() != `invalid platform path "usage"` {
		t.Fatalf("got %v", err)
	}
}

func TestDoPlatformRequest_InvalidMethod(t *testing.T) {
	_, _, err := newLoggedInService("tok").DoPlatformRequest("BAD METHOD", "/usage", nil)
	if err == nil {
		t.Fatal("expected request construction error for an invalid method")
	}
}

func TestDoPlatformRequest_NetworkError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)
	_, _, err := newLoggedInService("tok").DoPlatformRequest(http.MethodGet, "/usage", nil)
	if err == nil {
		t.Fatal("expected network error")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type failingReadCloser struct{}

func (failingReadCloser) Read([]byte) (int, error) { return 0, errReadFailed }
func (failingReadCloser) Close() error             { return nil }

var errReadFailed = &readError{}

type readError struct{}

func (*readError) Error() string { return "read failed" }

func TestDoPlatformRequest_ReadBodyError(t *testing.T) {
	orig := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = orig })
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: failingReadCloser{}}, nil
	})}

	status, body, err := newLoggedInService("tok").DoPlatformRequest(http.MethodGet, "/usage", nil)
	if err == nil {
		t.Fatal("expected read error")
	}
	if status != http.StatusOK || body != nil {
		t.Fatalf("unexpected status/body %d %v", status, body)
	}
}
