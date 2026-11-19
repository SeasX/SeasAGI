package mitm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestHTTPSInterceptInjectsLocalToken end-to-end verifies the key fix in the MITM interception path:
// an intercepted SDK carries the vendor's own key, so the proxy must rewrite it to the local gateway
// token before forwarding; otherwise the gateway never sees a valid token and always returns 401
// (this was original defect 1).
func TestHTTPSInterceptInjectsLocalToken(t *testing.T) {
	const localToken = "local-gateway-token"

	var gotAuth, gotAPIKey string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("x-api-key")
		if gotAuth != "Bearer "+localToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("gateway-ok"))
	}))
	defer gateway.Close()

	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}

	rules := NewRules()
	rules.Add("api.test.com")

	proxy := NewProxy("127.0.0.1:0", ca, rules, gateway.URL, nil)
	proxy.SetAccessToken(localToken)
	defer func() { _ = proxy.Stop() }()

	if err := proxy.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	caPEM, _ := ca.PEMBytes()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse("http://" + proxy.listener.Addr().String())
			},
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}

	req, err := http.NewRequest(http.MethodPost, "https://api.test.com/v1/messages", strings.NewReader(`{"model":"x"}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	// Simulate an intercepted Claude Code: it carries the vendor's own key
	req.Header.Set("Authorization", "Bearer vendor-key-must-be-overwritten")
	req.Header.Set("x-api-key", "vendor-anthropic-key")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do through proxy: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body = %q, want 200 (auth injection failed)", resp.StatusCode, string(body))
	}
	if string(body) != "gateway-ok" {
		t.Fatalf("body = %q, want gateway-ok", string(body))
	}
	if gotAuth != "Bearer "+localToken {
		t.Fatalf("gateway received Authorization %q, want local token", gotAuth)
	}
	if gotAPIKey != "" {
		t.Fatalf("x-api-key should be cleared before forwarding, got %q", gotAPIKey)
	}
}

// TestHTTPSInterceptWithoutTokenPassesVendorAuth regression guard: when no local token is set,
// the proxy should not rewrite the auth header (preserving the original passthrough semantics).
func TestHTTPSInterceptWithoutTokenPassesVendorAuth(t *testing.T) {
	var gotAuth string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer gateway.Close()

	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}

	rules := NewRules()
	rules.Add("api.test.com")

	proxy := NewProxy("127.0.0.1:0", ca, rules, gateway.URL, nil)
	// Do not call SetAccessToken
	defer func() { _ = proxy.Stop() }()

	if err := proxy.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	caPEM, _ := ca.PEMBytes()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse("http://" + proxy.listener.Addr().String())
			},
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}

	req, _ := http.NewRequest(http.MethodGet, "https://api.test.com/v1/models", nil)
	req.Header.Set("Authorization", "Bearer vendor-key")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do through proxy: %v", err)
	}
	defer resp.Body.Close()

	if gotAuth != "Bearer vendor-key" {
		t.Fatalf("Authorization without local token should pass through, got %q", gotAuth)
	}
}
