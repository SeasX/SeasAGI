package providers

// Gateway hop marker: hard loop rejection (PX-15, 2026-12-20).
//
// A local proxy in front of the gateway (CC Switch, CLIProxyAPI,
// CliRelay) can be configured to point back at the gateway
// itself: gateway -> proxy -> gateway -> ... until every timeout
// burns. The listing flow and the one-click coding-tool takeover
// warn about this topology in copy; this marker is the hard
// backstop behind the warnings.
//
// Every outbound request that leaves through the shared
// transport carries the X-SeasAGI-Hops header listing the
// instance id of each SeasAGI gateway it has passed through.
// Each client process generates one random instance id at
// startup. When an inbound request's hop list already contains
// THIS process's id, the request has looped back and the gateway
// rejects it immediately (see the gateway package's loop gate).
//
// A different instance's id in the list is fine: chaining one
// SeasAGI gateway into another as an upstream is a legitimate
// topology, and only a return to the SAME process proves a loop.

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
)

// HopHeader is the outbound marker header carrying the comma-
// separated instance ids a request has passed through.
const HopHeader = "X-SeasAGI-Hops"

// gatewayInstanceID identifies this client process to the hop
// marker. Generated once at startup; never persisted, never sent
// anywhere except the hop header of outbound requests.
var gatewayInstanceID = newGatewayInstanceID()

func newGatewayInstanceID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; fall
		// back to a fixed marker rather than crashing the client.
		return "seasagi-instance"
	}
	return hex.EncodeToString(b[:])
}

// GatewayInstanceID returns this process's hop-marker id.
func GatewayInstanceID() string {
	return gatewayInstanceID
}

// hopListContains reports whether a hop header value already
// lists the given instance id.
func hopListContains(headerValue, instanceID string) bool {
	for _, part := range strings.Split(headerValue, ",") {
		if strings.TrimSpace(part) == instanceID {
			return true
		}
	}
	return false
}

// RequestLoopedBack reports whether an inbound request has
// already passed through this gateway process (its hop header
// lists this instance's id).
func RequestLoopedBack(header http.Header) bool {
	return hopListContains(header.Get(HopHeader), gatewayInstanceID)
}

// stampHopHeader appends this instance's id to the request's hop
// header (in place; callers pass a clone when the original must
// not change). An id already in the list is not duplicated.
func stampHopHeader(req *http.Request) {
	if hopListContains(req.Header.Get(HopHeader), gatewayInstanceID) {
		return
	}
	if existing := req.Header.Get(HopHeader); existing != "" {
		req.Header.Set(HopHeader, existing+", "+gatewayInstanceID)
		return
	}
	req.Header.Set(HopHeader, gatewayInstanceID)
}
