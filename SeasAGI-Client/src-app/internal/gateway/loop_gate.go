package gateway

// Inbound loop gate (PX-15, 2026-12-20): the hard backstop
// behind the listing-flow and coding-tool takeover warnings
// about local proxies pointing back at the gateway.
//
// Every outbound request the client makes carries the
// X-SeasAGI-Hops header with the instance id of each SeasAGI
// gateway it passed through (see the providers package). If an
// inference request arrives whose hop list already contains
// THIS process's id, it has looped back — typically because a
// local proxy (CC Switch, CLIProxyAPI, CliRelay) was configured
// with the gateway as its own upstream. Reject it immediately
// with a self-explanatory error instead of proxying it around
// the loop until timeouts burn.
//
// Requests from a DIFFERENT SeasAGI instance pass: chaining one
// gateway into another as an upstream is legitimate, and only a
// return to the same process proves a loop. Non-inference paths
// (landing page, health, the signed node entry) are not gated.

import (
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// hopLoopGate wraps the gateway mux with the loop rejection
// described above.
func hopLoopGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isInferencePath(r.URL.Path) && providers.RequestLoopedBack(r.Header) {
			writeJSONErrorCode(w, http.StatusBadRequest, "gateway_loop", "request loop detected: this request already passed through this SeasAGI gateway. A local proxy (CC Switch, CLIProxyAPI, CliRelay) is likely pointing back at the gateway as its own upstream; put the proxy behind the gateway as an upstream channel instead.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isInferencePath reports whether a gateway path carries model
// traffic (as opposed to the landing page, health probe, or the
// signed node entry).
func isInferencePath(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1beta/")
}
