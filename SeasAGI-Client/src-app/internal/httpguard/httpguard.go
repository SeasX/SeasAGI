package httpguard

import (
	"net"
	"net/http"
	"strings"
)

// maxBodyBytes limits the request body of the local HTTP entry point so a single request cannot exhaust memory.
const maxBodyBytes = 1 << 20

// LocalOnly allows access from loopback addresses only and validates Host/Origin to prevent arbitrary web pages from making cross-origin calls through the browser.
// It is intended only for local services bound to 127.0.0.1 (WebUI / A2A).
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHost(r.Host) {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			if !isLocalOrigin(origin) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
		}
		// Reject connections from non-local machines even if the listener is misconfigured to a non-loopback address (CL-S21).
		if !IsLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "client not allowed", http.StatusForbidden)
			return
		}
		if r.Body != nil {
			if r.ContentLength > maxBodyBytes {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// isLocalHost reports whether Host is localhost/127.0.0.1/[::1] (an optional port is allowed).
func isLocalHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// IsLoopbackRemoteAddr reports whether the TCP peer address (RemoteAddr) is loopback.
// An empty address is treated as untrusted so requests are not allowed when peer information is missing.
func IsLoopbackRemoteAddr(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// IsLocalOrigin reports whether Origin points to the local machine (http/https and ports are allowed).
// Used by entry points such as WebSocket that need to reuse the same check logic.
func IsLocalOrigin(origin string) bool {
	trimmed := strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	if idx := strings.Index(trimmed, "/"); idx >= 0 {
		trimmed = trimmed[:idx]
	}
	return isLocalHost(trimmed)
}

// isLocalOrigin reports whether Origin points to the local machine (http/https and ports are allowed).
func isLocalOrigin(origin string) bool {
	return IsLocalOrigin(origin)
}
