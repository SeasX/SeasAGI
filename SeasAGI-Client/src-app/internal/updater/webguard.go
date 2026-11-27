package updater

import (
	"net"
	"strings"
)

// WebBindAllowed reports whether the embedded web UI may bind to host (MAG-14).
//
// The gate is closed by default: only loopback binds are permitted. Wildcard
// addresses (0.0.0.0, ::), LAN addresses and hostnames other than localhost are
// rejected so the local web form cannot be exposed to remote clients.
func WebBindAllowed(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "" {
		return false
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimSuffix(h, ".")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
