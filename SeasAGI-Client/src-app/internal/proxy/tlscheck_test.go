package proxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

func selfSignedLeaf(t *testing.T, dnsNames ...string) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	cn := "upstream"
	if len(dnsNames) > 0 {
		cn = dnsNames[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              dnsNames,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	return cert
}

func TestVerifyUpstreamTLSHostnameMatch(t *testing.T) {
	leaf := selfSignedLeaf(t, "api.example.com")
	state := tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{leaf},
		VerifiedChains:   [][]*x509.Certificate{{leaf}},
	}

	if err := VerifyUpstreamTLS("api.example.com:443", state, "api.example.com"); err != nil {
		t.Fatalf("matching hostname should verify: %v", err)
	}
	// expectedHost empty falls back to the dialed host (port stripped).
	if err := VerifyUpstreamTLS("api.example.com:443", state, ""); err != nil {
		t.Fatalf("host fallback should verify: %v", err)
	}
	// expectedHost may carry a port as well.
	if err := VerifyUpstreamTLS("api.example.com", state, "api.example.com:443"); err != nil {
		t.Fatalf("hostname with port should verify: %v", err)
	}
}

func TestVerifyUpstreamTLSHostnameMismatch(t *testing.T) {
	leaf := selfSignedLeaf(t, "api.example.com")
	state := tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{leaf},
		VerifiedChains:   [][]*x509.Certificate{{leaf}},
	}

	err := VerifyUpstreamTLS("api.example.com:443", state, "evil.example.com")
	if err == nil {
		t.Fatal("hostname mismatch must be rejected")
	}
	if !errors.Is(err, ErrHostnameMismatch) {
		t.Fatalf("expected ErrHostnameMismatch, got %v", err)
	}
}

func TestVerifyUpstreamTLSRejectsUnverifiedChain(t *testing.T) {
	leaf := selfSignedLeaf(t, "api.example.com")
	// No VerifiedChains (e.g. InsecureSkipVerify handshake): the self-signed
	// leaf must not be accepted against the system roots.
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
	if err := VerifyUpstreamTLS("api.example.com", state, ""); err == nil {
		t.Fatal("self-signed leaf without verified chain must be rejected")
	}
}

func TestVerifyUpstreamTLSNoPeerCertificate(t *testing.T) {
	if err := VerifyUpstreamTLS("api.example.com", tls.ConnectionState{}, ""); err == nil {
		t.Fatal("missing peer certificate must be rejected")
	}
	if err := VerifyUpstreamTLS("", tls.ConnectionState{}, ""); err == nil {
		t.Fatal("missing host must be rejected")
	}
}

type fakeTimeoutError struct{}

func (fakeTimeoutError) Error() string   { return "i/o timeout" }
func (fakeTimeoutError) Timeout() bool   { return true }
func (fakeTimeoutError) Temporary() bool { return false }

func TestClassifyNetworkError(t *testing.T) {
	refused := &net.OpError{
		Op:  "dial",
		Net: "tcp",
		Err: os.NewSyscallError("connect", syscall.ECONNREFUSED),
	}
	dnsErr := &net.DNSError{Err: "no such host", Name: "api.example.com", IsNotFound: true}

	cases := []struct {
		name string
		err  error
		want NetworkErrorClass
	}{
		{"nil", nil, NetworkErrorOther},
		{"dns", dnsErr, NetworkErrorDNS},
		{"dns-wrapped", fmt.Errorf("egress detection failed: %w", dnsErr), NetworkErrorDNS},
		{"tls-record-header", &tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}, NetworkErrorTLS},
		{"tls-unknown-authority", &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, NetworkErrorTLS},
		{"tls-hostname-mismatch", fmt.Errorf("%w: %q", ErrHostnameMismatch, "evil.example.com"), NetworkErrorTLS},
		{"timeout", fakeTimeoutError{}, NetworkErrorTimeout},
		{"timeout-wrapped", fmt.Errorf("dial: %w", fakeTimeoutError{}), NetworkErrorTimeout},
		{"deadline", fmt.Errorf("connect: %w", context.DeadlineExceeded), NetworkErrorTimeout},
		{"connection-refused", refused, NetworkErrorConnectionRefused},
		{"connection-refused-wrapped", fmt.Errorf("probe: %w", refused), NetworkErrorConnectionRefused},
		{"other", errors.New("boom"), NetworkErrorOther},
	}

	for _, c := range cases {
		if got := ClassifyNetworkError(c.err); got != c.want {
			t.Errorf("ClassifyNetworkError(%s) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNeedCanaryDefaultOff(t *testing.T) {
	t.Setenv(canaryRegionEnv, "")
	enabled, reason := NeedCanary()
	if enabled {
		t.Fatal("regional canary/handoff must be disabled by default")
	}
	if reason == "" {
		t.Fatal("disabled canary should explain why")
	}

	t.Setenv(canaryRegionEnv, "ap-southeast-1")
	enabled, region := NeedCanary()
	if !enabled {
		t.Fatal("explicit region opt-in should enable canary")
	}
	if region != "ap-southeast-1" {
		t.Fatalf("region = %q, want ap-southeast-1", region)
	}
}
