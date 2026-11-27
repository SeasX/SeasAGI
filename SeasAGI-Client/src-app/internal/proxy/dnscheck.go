package proxy

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// MAG-12: active DNS anomaly detection.
//
// DNSDetector performs a bounded, active resolution of a host so a canary can
// attribute resolution failures and timeouts that passive error classification
// alone cannot. It never pins resolvers, rewrites DNS or disables caching: it
// only issues one lookup through the injected resolver (the system resolver by
// default) and classifies the outcome with ClassifyNetworkError.

// dnsCanaryEnv is the explicit opt-in for the active DNS canary.
const dnsCanaryEnv = "SEASAGI_PROXY_DNS_CANARY"

// DNSDetector actively resolves hosts for the DNS canary. The lookup function is
// injectable so tests can exercise every outcome without touching the network.
type DNSDetector struct {
	lookup func(ctx context.Context, host string) ([]string, error)
}

// NewDNSDetector creates a detector. A nil lookup falls back to the system
// resolver, so production code needs no wiring while tests can inject a fake.
func NewDNSDetector(lookup func(ctx context.Context, host string) ([]string, error)) *DNSDetector {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupHost
	}
	return &DNSDetector{lookup: lookup}
}

// Check resolves host within timeout and classifies the outcome. On success it
// returns ok=true with an empty class. Resolution failures and timeouts are
// returned with a NetworkErrorClass (dns or timeout) alongside the underlying
// error.
func (d *DNSDetector) Check(host string, timeout time.Duration) (bool, NetworkErrorClass, error) {
	if d == nil || d.lookup == nil {
		return false, NetworkErrorOther, fmt.Errorf("dns: detector not configured")
	}
	host = normalizeTLSHost(host)
	if host == "" {
		return false, NetworkErrorDNS, fmt.Errorf("dns: empty host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	addrs, err := d.lookup(ctx, host)
	if err != nil {
		return false, ClassifyNetworkError(err), err
	}
	if len(addrs) == 0 {
		return false, NetworkErrorDNS, fmt.Errorf("dns: no addresses for %q", host)
	}
	return true, "", nil
}

// NeedDNSCanary reports whether active DNS anomaly detection should run.
//
// The DNS canary is OFF by default: it only runs when SEASAGI_PROXY_DNS_CANARY
// carries an explicit truthy value, mirroring NeedCanary's opt-in discipline so
// no probe traffic is generated without explicit consent.
func NeedDNSCanary() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(dnsCanaryEnv))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
