package urlguard

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// ValidateSecureURL enforces HTTPS for outbound URLs.
// Local addresses such as http://localhost, http://127.0.0.1, and http://[::1] are allowed only when allowLoopbackHTTP is true,
// for compatibility with local model servers (Ollama/vLLM) and local enterprise deployments.
func ValidateSecureURL(raw string, allowLoopbackHTTP bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if u.User != nil {
		return fmt.Errorf("url must not contain userinfo")
	}
	if u.Host == "" {
		return fmt.Errorf("url has no host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowLoopbackHTTP && IsLoopbackHost(u.Host) {
			return nil
		}
		return fmt.Errorf("refusing non-https url: %s", u.Host)
	default:
		return fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}
}

// IsLoopbackHost reports whether host[:port] points to a loopback address.
func IsLoopbackHost(hostport string) bool {
	host := HostOnly(hostport)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HostOnly strips the port and IPv6 brackets and returns the bare host.
func HostOnly(hostport string) string {
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.Trim(host, "[]")
}

// RejectLinkLocalHost rejects link-local/unspecified/multicast targets (including the cloud metadata address 169.254.169.254),
// while allowing loopback and private addresses. Used for outbound requests that carry credentials with user-configured targets, to prevent them from being used as SSRF stepping stones.
func RejectLinkLocalHost(hostport string) error {
	host := HostOnly(hostport)
	if host == "" {
		return fmt.Errorf("target host is empty")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("refusing link-local or non-routable target: %s", host)
	}
	return nil
}

// SecureRedirect is the unified redirect policy for outbound requests carrying credentials:
// at most 5 hops; no https→http downgrade; strip credential headers across hosts so the key is not carried to other hosts by 30x responses.
func SecureRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("stopped after 5 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	prev := via[len(via)-1].URL
	if strings.EqualFold(prev.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
		return fmt.Errorf("refusing redirect downgrade to %s", req.URL.Scheme)
	}
	if !strings.EqualFold(prev.Hostname(), req.URL.Hostname()) {
		req.Header.Del("Authorization")
		req.Header.Del("X-Api-Key")
		req.Header.Del("X-Goog-Api-Key")
	}
	return nil
}

// ValidateProxyTarget validates the CONNECT target of the MITM proxy: it rejects loopback, link-local, unspecified, and multicast addresses.
// Private addresses are kept to support enterprise intranet APIs.
func ValidateProxyTarget(hostport string) error {
	host := HostOnly(hostport)
	if host == "" {
		return fmt.Errorf("proxy target host is empty")
	}
	if strings.EqualFold(host, "localhost") {
		return fmt.Errorf("refusing proxy target %q", host)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("refusing proxy target %s", host)
	}
	return nil
}
