package proxy

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// errReadCloser simulates an echo response body failing during the read phase.
type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (errReadCloser) Close() error             { return nil }

// fakeRoundTripper returns preset responses directly, used to construct rare branches.
type fakeRoundTripper struct {
	resp *http.Response
	err  error
}

func (f fakeRoundTripper) RoundTrip(*http.Request) (*http.Response, error) { return f.resp, f.err }

// ipEchoServer returns a fake echo service with a fixed IP.
func ipEchoServer(t *testing.T, ip string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, ip)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEgressDetectSuccessAndCache(t *testing.T) {
	srv := ipEchoServer(t, "203.0.113.7")
	mgr := NewEgressManager(srv.URL, time.Minute)

	ip, err := mgr.DetectEgressIP("")
	if err != nil {
		t.Fatalf("detect should succeed: %v", err)
	}
	if ip != "203.0.113.7" {
		t.Fatalf("ip = %q, want 203.0.113.7", ip)
	}
	if got := mgr.CacheStats(); got != 1 {
		t.Fatalf("CacheStats = %d, want 1", got)
	}

	// The second call should hit the cache directly (no longer contacting the echo service).
	ip, err = mgr.DetectEgressIP("")
	if err != nil || ip != "203.0.113.7" {
		t.Fatalf("cached detect = %q err=%v", ip, err)
	}
}

func TestEgressDetectProxyAddrParseError(t *testing.T) {
	mgr := NewEgressManager("http://unused.invalid", time.Minute)
	if _, err := mgr.DetectEgressIP("http://[::1"); err == nil {
		t.Fatal("invalid proxy address must be rejected")
	}
}

func TestEgressDetectEchoStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	mgr := NewEgressManager(srv.URL, time.Minute)
	if _, err := mgr.DetectEgressIP(""); err == nil {
		t.Fatal("non-200 echo response must fail")
	}
}

func TestEgressDetectInvalidIP(t *testing.T) {
	srv := ipEchoServer(t, "not-an-ip")
	mgr := NewEgressManager(srv.URL, time.Minute)
	if _, err := mgr.DetectEgressIP(""); err == nil {
		t.Fatal("invalid IP from echo must fail")
	}
}

func TestEgressDetectReadError(t *testing.T) {
	mgr := NewEgressManager("http://unused.invalid", time.Minute)
	mgr.httpClient = &http.Client{
		Transport: fakeRoundTripper{resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       errReadCloser{},
		}},
	}
	if _, err := mgr.DetectEgressIP(""); err == nil {
		t.Fatal("read failure must surface as an error")
	}
}

func TestEgressWarmClearStats(t *testing.T) {
	srv := ipEchoServer(t, "198.51.100.9")
	mgr := NewEgressManager(srv.URL, time.Minute)

	mgr.WarmEgressIP("")
	deadline := time.Now().Add(2 * time.Second)
	for mgr.CacheStats() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if mgr.CacheStats() == 0 {
		t.Fatal("WarmEgressIP should populate the cache")
	}

	mgr.ClearCache()
	if got := mgr.CacheStats(); got != 0 {
		t.Fatalf("ClearCache should empty the cache, got %d", got)
	}
}

func TestOutboundTLSConfigPreservesPreviousVerify(t *testing.T) {
	sentinel := errors.New("prev verify failed")
	base := &tls.Config{
		VerifyConnection: func(tls.ConnectionState) error { return sentinel },
	}
	cfg := outboundTLSConfig(base)
	if err := cfg.VerifyConnection(tls.ConnectionState{}); !errors.Is(err, sentinel) {
		t.Fatalf("previous VerifyConnection should run first, got %v", err)
	}
}

// startTCPEchoListener starts a listener that only accepts a connection and closes immediately.
func startTCPEchoListener(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return l.Addr().String()
}

func TestHealthCheckerReachableCaches(t *testing.T) {
	addr := startTCPEchoListener(t)
	h := NewHealthChecker(500*time.Millisecond, time.Minute, time.Minute)

	if !h.IsReachable(addr) {
		t.Fatal("listening port should be reachable")
	}
	// The second call hits the cache (within the healthy TTL).
	if !h.IsReachable(addr) {
		t.Fatal("cached healthy status should report reachable")
	}

	h.ClearCache()
	if got := len(h.GetAllStatuses()); got != 0 {
		t.Fatalf("ClearCache should empty statuses, got %d", got)
	}
}

func TestHealthCheckerUnhealthyCacheHit(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	h := NewHealthChecker(300*time.Millisecond, time.Minute, time.Minute)
	if h.IsReachable(addr) {
		t.Fatal("closed port should be unreachable")
	}
	// The second call hits the cache within unhealthyTTL (the Reachable=false branch).
	if h.IsReachable(addr) {
		t.Fatal("cached unhealthy status should report unreachable")
	}
}

func TestDNSDetectorNilAndEmptyHost(t *testing.T) {
	// A nil lookup falls back to the system resolver.
	d := NewDNSDetector(nil)
	if d == nil || d.lookup == nil {
		t.Fatal("nil lookup should fall back to the system resolver")
	}

	// An unconfigured detector.
	if _, class, err := (*DNSDetector)(nil).Check("example.com", time.Second); err == nil || class != NetworkErrorOther {
		t.Fatalf("nil detector: class=%q err=%v", class, err)
	}

	// An empty hostname.
	if _, class, err := d.Check("", time.Second); err == nil || class != NetworkErrorDNS {
		t.Fatalf("empty host: class=%q err=%v", class, err)
	}
}

func TestVerifyUpstreamTLSIntermediatesLoop(t *testing.T) {
	leaf := selfSignedLeaf(t, "a.example.com")
	extra := selfSignedLeaf(t, "b.example.com")
	state := tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{leaf, extra},
	}
	// Without VerifiedChains, system root verification is required; a self-signed chain is rejected inevitably.
	if err := VerifyUpstreamTLS("a.example.com", state, ""); err == nil {
		t.Fatal("self-signed chain without verified chain must be rejected")
	}
}

func TestClassifyNetworkErrorExtraBranches(t *testing.T) {
	if got := ClassifyNetworkError(os.ErrDeadlineExceeded); got != NetworkErrorTimeout {
		t.Fatalf("deadline exceeded = %q, want timeout", got)
	}
	if got := ClassifyNetworkError(errors.New("dial tcp 127.0.0.1:1: connection refused")); got != NetworkErrorConnectionRefused {
		t.Fatalf("refused string = %q, want connection_refused", got)
	}
}
