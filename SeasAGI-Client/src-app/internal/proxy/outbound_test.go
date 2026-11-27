package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestTLSServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOutboundTLSConfigEnforcesUpstreamHostname(t *testing.T) {
	srv := newTestTLSServer(t)
	leaf := srv.Certificate()
	cfg := outboundTLSConfig(nil)

	// A name the certificate is valid for passes the hostname check.
	match := tls.ConnectionState{
		ServerName:       "example.com", // a SAN of the httptest certificate
		PeerCertificates: []*x509.Certificate{leaf},
		VerifiedChains:   [][]*x509.Certificate{{leaf}},
	}
	if err := cfg.VerifyConnection(match); err != nil {
		t.Fatalf("matching hostname should be accepted: %v", err)
	}

	// A name the certificate is not valid for must be rejected.
	mismatch := tls.ConnectionState{
		ServerName:       "not-the-server.invalid",
		PeerCertificates: []*x509.Certificate{leaf},
		VerifiedChains:   [][]*x509.Certificate{{leaf}},
	}
	if err := cfg.VerifyConnection(mismatch); err == nil {
		t.Fatal("hostname mismatch must be rejected")
	}
}

func TestOutboundTransportAcceptsMatchingCert(t *testing.T) {
	srv := newTestTLSServer(t)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	serverAddr := srv.Listener.Addr().String()
	transport := newOutboundTransport(nil)
	transport.TLSClientConfig.RootCAs = pool
	// Reach the trusted test server at a hostname its certificate covers.
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, serverAddr)
	}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	resp, err := client.Get("https://example.com/")
	if err != nil {
		t.Fatalf("request to matching TLS server should succeed: %v", err)
	}
	resp.Body.Close()
}

func TestOutboundTransportRejectsHostnameMismatch(t *testing.T) {
	srv := newTestTLSServer(t)

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	serverAddr := srv.Listener.Addr().String()
	transport := newOutboundTransport(nil)
	transport.TLSClientConfig.RootCAs = pool
	// The chain is trusted but the requested host is absent from the cert SANs.
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, serverAddr)
	}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	if resp, err := client.Get("https://not-the-server.invalid/"); err == nil {
		resp.Body.Close()
		t.Fatal("hostname mismatch must be rejected")
	}
}

func TestHealthCheckerClassifiesConnectionRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	h := NewHealthChecker(500*time.Millisecond, time.Minute, time.Minute)
	if h.IsReachable(addr) {
		t.Fatal("closed port should be unreachable")
	}
	statuses := h.GetAllStatuses()
	if len(statuses) != 1 {
		t.Fatalf("expected one status, got %d", len(statuses))
	}
	if statuses[0].ErrorClass != NetworkErrorConnectionRefused {
		t.Fatalf("ErrorClass = %q, want %q", statuses[0].ErrorClass, NetworkErrorConnectionRefused)
	}
}
