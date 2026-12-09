package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
)

// ErrHostnameMismatch reports that the upstream certificate is not valid for
// the host the client intended to reach (MAG-12).
var ErrHostnameMismatch = errors.New("tls: certificate hostname mismatch")

// NetworkErrorClass buckets network failures for canary metrics (MAG-12).
type NetworkErrorClass string

const (
	NetworkErrorDNS               NetworkErrorClass = "dns"
	NetworkErrorTLS               NetworkErrorClass = "tls"
	NetworkErrorTimeout           NetworkErrorClass = "timeout"
	NetworkErrorConnectionRefused NetworkErrorClass = "connection_refused"
	NetworkErrorOther             NetworkErrorClass = "other"
)

// VerifyUpstreamTLS verifies that the upstream TLS peer is valid for host.
//
// It never disables certificate verification, never pins DNS, and performs no
// name resolution of its own: the expected name is matched against the SANs of
// the certificate the peer presented. When the handshake already produced
// VerifiedChains the chain is trusted and only the hostname binding is
// re-checked; otherwise the leaf is verified against the system roots so an
// InsecureSkipVerify-style state cannot slip through.
func VerifyUpstreamTLS(host string, tlsState tls.ConnectionState, expectedHost string) error {
	name := normalizeTLSHost(expectedHost)
	if name == "" {
		name = normalizeTLSHost(host)
	}
	if name == "" {
		return fmt.Errorf("tls: no host to verify")
	}
	if len(tlsState.PeerCertificates) == 0 {
		return fmt.Errorf("tls: no peer certificate for %q", name)
	}

	leaf := tlsState.PeerCertificates[0]
	if len(tlsState.VerifiedChains) > 0 && len(tlsState.VerifiedChains[0]) > 0 {
		if err := leaf.VerifyHostname(name); err != nil {
			return fmt.Errorf("%w: %q: %v", ErrHostnameMismatch, name, err)
		}
		return nil
	}

	roots, err := x509.SystemCertPool()
	if err != nil {
		return fmt.Errorf("tls: load system roots: %w", err)
	}
	intermediates := x509.NewCertPool()
	for _, cert := range tlsState.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	_, err = leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		DNSName:       name,
	})
	if err != nil {
		var hostnameErr x509.HostnameError
		if errors.As(err, &hostnameErr) {
			return fmt.Errorf("%w: %q: %v", ErrHostnameMismatch, name, err)
		}
		return fmt.Errorf("tls: verify upstream chain for %q: %w", name, err)
	}
	return nil
}

// normalizeTLSHost strips an optional port, IPv6 brackets and trailing dot so a
// dial address can be compared against certificate SANs.
func normalizeTLSHost(host string) string {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "" {
		return ""
	}
	if split, _, err := net.SplitHostPort(h); err == nil {
		h = split
	}
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	return strings.TrimSuffix(h, ".")
}

// ClassifyNetworkError buckets err for canary metrics. Classification only
// inspects the error value; it never changes DNS behavior or pins resolvers.
func ClassifyNetworkError(err error) NetworkErrorClass {
	if err == nil {
		return NetworkErrorOther
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return NetworkErrorDNS
	}

	var (
		hostnameErr         x509.HostnameError
		unknownAuthorityErr x509.UnknownAuthorityError
		invalidCertErr      x509.CertificateInvalidError
		systemRootsErr      x509.SystemRootsError
		recordHeaderErr     *tls.RecordHeaderError
		certVerifyErr       *tls.CertificateVerificationError
	)
	if errors.As(err, &hostnameErr) ||
		errors.As(err, &unknownAuthorityErr) ||
		errors.As(err, &invalidCertErr) ||
		errors.As(err, &systemRootsErr) ||
		errors.As(err, &recordHeaderErr) ||
		errors.As(err, &certVerifyErr) {
		return NetworkErrorTLS
	}
	if errors.Is(err, ErrHostnameMismatch) || strings.HasPrefix(strings.ToLower(err.Error()), "tls:") {
		return NetworkErrorTLS
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return NetworkErrorTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return NetworkErrorTimeout
	}

	if errors.Is(err, syscall.ECONNREFUSED) {
		return NetworkErrorConnectionRefused
	}
	if msg := strings.ToLower(err.Error()); strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused") {
		// "actively refused" is the Windows phrasing of ECONNREFUSED.
		return NetworkErrorConnectionRefused
	}

	return NetworkErrorOther
}

// canaryRegionEnv is the explicit opt-in for regional canary/handoff probing.
const canaryRegionEnv = "SEASAGI_PROXY_CANARY_REGION"

// NeedCanary reports whether regional canary / egress handoff should run and,
// when it should, which region explicitly opted in.
//
// Regional canary and handoff are OFF by default: nothing is inferred from geo
// IP, DNS or handshake data, and no probe runs unless SEASAGI_PROXY_CANARY_REGION
// carries an explicit region value.
func NeedCanary() (bool, string) {
	region := strings.TrimSpace(os.Getenv(canaryRegionEnv))
	if region == "" {
		return false, "regional canary/handoff disabled by default"
	}
	return true, region
}
