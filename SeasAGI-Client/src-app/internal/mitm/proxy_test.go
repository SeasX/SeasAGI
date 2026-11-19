package mitm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// setupTestProxy creates a test Proxy + a test gateway server.
func setupTestProxy(t *testing.T, rules *Rules) (*Proxy, *httptest.Server, func()) {
	t.Helper()

	// Create CA
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}

	// Create a test gateway (returns a fixed response)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("gateway-response"))
	}))

	// Create the Proxy on a random port
	proxy := NewProxy("127.0.0.1:0", ca, rules, gateway.URL, nil)

	cleanup := func() {
		_ = proxy.Stop()
		gateway.Close()
	}
	return proxy, gateway, cleanup
}

func TestProxyStartStopHealth(t *testing.T) {
	rules := NewRules()
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	if proxy.IsHealthy() {
		t.Error("should not be healthy before Start")
	}

	ctx := context.Background()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Wait a short while for the server to become fully ready
	time.Sleep(50 * time.Millisecond)

	if !proxy.IsHealthy() {
		t.Error("should be healthy after Start")
	}

	if err := proxy.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	if proxy.IsHealthy() {
		t.Error("should not be healthy after Stop")
	}
}

func TestProxyStopIdempotent(t *testing.T) {
	rules := NewRules()
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	ctx := context.Background()
	_ = proxy.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Calling Stop twice in a row should not panic
	if err := proxy.Stop(); err != nil {
		t.Fatalf("first Stop: %v", err)
	}
	if err := proxy.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestProxyStartDoubleError(t *testing.T) {
	rules := NewRules()
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	ctx := context.Background()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("first Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	// The second Start should return an error
	if err := proxy.Start(ctx); err == nil {
		t.Error("second Start should return error")
	}
}

func TestHTTPPassthrough(t *testing.T) {
	// Create a target server
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("target-ok"))
	}))
	defer target.Close()

	targetURL, _ := url.Parse(target.URL)
	targetHost := targetURL.Host

	rules := NewRules() // empty rules; intercept nothing
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	ctx := context.Background()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	// Send an HTTP request to the target through the proxy
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse("http://" + proxy.listener.Addr().String())
			},
		},
	}

	resp, err := client.Get("http://" + targetHost + "/test")
	if err != nil {
		t.Fatalf("Get through proxy: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status: got %d, want %d", resp.StatusCode, http.StatusOK)
	}

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "target-ok" {
		t.Errorf("body: got %q, want %q", string(body), "target-ok")
	}
}

func TestHTTPSIntercept(t *testing.T) {
	rules := NewRules()
	rules.Add("api.test.com")

	proxy, gateway, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	ctx := context.Background()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	proxyAddr := proxy.listener.Addr().String()

	// Create a TLS client that trusts our CA
	caPEM, _ := proxy.ca.PEMBytes()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse("http://" + proxyAddr)
			},
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
	}

	resp, err := client.Get("https://api.test.com/v1/models")
	if err != nil {
		t.Fatalf("Get through proxy: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "gateway-response" {
		t.Errorf("body: got %q, want %q", string(body), "gateway-response")
	}

	_ = gateway
}

func TestHTTPSPassthrough(t *testing.T) {
	// Create a real HTTPS target server
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("https-passthrough-ok"))
	}))
	defer target.Close()

	targetURL, _ := url.Parse(target.URL)
	targetHost := targetURL.Host

	rules := NewRules() // empty rules; intercept nothing
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	// Loopback targets are rejected by policy in handleConnect (CL-S18); here we directly verify tunnel forwarding itself.
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.URL.Host
		if host == "" {
			host = r.Host
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		proxy.passthroughConnect(w, r, host)
	}))
	defer front.Close()

	// The client trusts the target server's self-signed certificate
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse(front.URL)
			},
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	resp, err := client.Get("https://" + targetHost + "/test")
	if err != nil {
		t.Fatalf("Get through proxy: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "https-passthrough-ok" {
		t.Errorf("body: got %q, want %q", string(body), "https-passthrough-ok")
	}
}

func TestNonAIDomainPassthrough(t *testing.T) {
	// Create a target HTTP server
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("non-ai-ok"))
	}))
	defer target.Close()

	targetURL, _ := url.Parse(target.URL)
	targetHost := targetURL.Host

	// The rules contain only AI domains, not the target domain
	rules := NewDefaultRules()
	proxy, _, cleanup := setupTestProxy(t, rules)
	defer cleanup()

	ctx := context.Background()
	if err := proxy.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse("http://" + proxy.listener.Addr().String())
			},
		},
	}

	resp, err := client.Get("http://" + targetHost + "/test")
	if err != nil {
		t.Fatalf("Get through proxy: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if string(body) != "non-ai-ok" {
		t.Errorf("body: got %q, want %q", string(body), "non-ai-ok")
	}
}
