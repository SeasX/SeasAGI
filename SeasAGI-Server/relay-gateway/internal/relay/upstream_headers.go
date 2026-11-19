package relay

import (
	"net/http"
	"strings"
)

// Upstream response header allowlist. Previously it forwarded everything via `for k, v := range resp.Header`,
// which copied upstream Set-Cookie, Authorization, WWW-Authenticate, and hop-by-hop headers
// verbatim into the client domain, causing session header pollution and internal information leaks (P1-10).
//
// An allowlist is used instead of a denylist: newly added upstream headers are not forwarded by default and must be added explicitly.
// Content-Length and Transfer-Encoding are handled by Go's response writer itself;
// copying them conflicts with streaming/chunked responses, so they are deliberately excluded.
func copyUpstreamHeaders(dst, src http.Header) {
	for name, values := range src {
		if !allowUpstreamHeader(name) {
			continue
		}
		for _, v := range values {
			dst.Add(name, v)
		}
	}
}

func allowUpstreamHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Content-Type", "Cache-Control", "ETag", "Last-Modified",
		"Expires", "Vary", "X-Request-Id", "Retry-After":
		return true
	}
	// Rate-limit visibility headers from OpenAI-compatible upstreams (case is normalized by CanonicalHeaderKey before checking).
	return strings.HasPrefix(strings.ToLower(http.CanonicalHeaderKey(name)), "x-ratelimit-")
}
