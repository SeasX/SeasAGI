package proxy

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// outboundTLSConfig returns the TLS config used for every outbound egress
// request. It enforces VerifyUpstreamTLS on each connection (MAG-12) instead of
// ever setting InsecureSkipVerify. An existing config is cloned and merged: any
// VerifyConnection hook already present is preserved and run before the
// upstream hostname/chain check, so this augments rather than overrides it.
func outboundTLSConfig(base *tls.Config) *tls.Config {
	var cfg *tls.Config
	if base != nil {
		cfg = base.Clone()
	} else {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	prevVerify := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if prevVerify != nil {
			if err := prevVerify(cs); err != nil {
				return err
			}
		}
		return VerifyUpstreamTLS(cs.ServerName, cs, cs.ServerName)
	}
	return cfg
}

// newOutboundTransport builds an outbound HTTP transport with upstream TLS
// verification wired in. A nil proxy means a direct connection.
func newOutboundTransport(proxy *url.URL) *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	var transport *http.Transport
	if ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	transport.TLSClientConfig = outboundTLSConfig(transport.TLSClientConfig)
	return transport
}

// EgressManager manages egress IP detection and same-group sharing detection.
type EgressManager struct {
	mu          sync.RWMutex
	cache       map[string]*egressEntry // proxyAddr → entry
	cacheTTL    time.Duration
	echoURL     string
	httpClient  *http.Client
	rotationMap map[string]string // providerName → rotationGroup
}

type egressEntry struct {
	IP        string
	ProxyAddr string
	CheckedAt time.Time
}

// NewEgressManager creates an egress IP manager.
func NewEgressManager(echoURL string, cacheTTL time.Duration) *EgressManager {
	if echoURL == "" {
		echoURL = "https://api64.ipify.org"
	}
	return &EgressManager{
		cache:       make(map[string]*egressEntry),
		cacheTTL:    cacheTTL,
		echoURL:     echoURL,
		httpClient:  &http.Client{Timeout: 10 * time.Second, Transport: newOutboundTransport(nil)},
		rotationMap: make(map[string]string),
	}
}

// SetRotationGroup sets the rotation group for a provider.
// Providers in the same rotation group share an auth system and should not share an egress IP.
func (m *EgressManager) SetRotationGroup(providerName, group string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rotationMap[providerName] = group
}

// DetectEgressIP detects the egress IP of the specified proxy.
// An empty proxyAddr means a direct connection.
func (m *EgressManager) DetectEgressIP(proxyAddr string) (string, error) {
	// Check the cache
	m.mu.RLock()
	if entry, ok := m.cache[proxyAddr]; ok && time.Since(entry.CheckedAt) < m.cacheTTL {
		m.mu.RUnlock()
		return entry.IP, nil
	}
	m.mu.RUnlock()

	// Detect through the specified proxy
	client := m.httpClient
	if proxyAddr != "" {
		u, err := url.Parse(proxyAddr)
		if err != nil {
			return "", fmt.Errorf("parse proxy addr: %w", err)
		}
		client = &http.Client{Timeout: 10 * time.Second, Transport: newOutboundTransport(u)}
	}

	resp, err := client.Get(m.echoURL)
	if err != nil {
		return "", fmt.Errorf("egress detection failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("echo service returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read echo response: %w", err)
	}

	ip := string(body)
	if net.ParseIP(ip) == nil {
		return "", fmt.Errorf("invalid IP from echo: %s", ip)
	}

	// Update the cache
	m.mu.Lock()
	m.cache[proxyAddr] = &egressEntry{IP: ip, ProxyAddr: proxyAddr, CheckedAt: time.Now()}
	m.mu.Unlock()

	return ip, nil
}

// EgressSharingResult represents the same-group IP sharing detection result.
type EgressSharingResult struct {
	Group     string
	Providers []string
	ProxyIPs  map[string]string // providerName → egressIP
	Shared    bool              // Whether sharing exists
	SharedIPs []string          // Shared IPs
}

// AnalyzeEgressSharing analyzes egress IP sharing within the same rotation group.
// proxyMap: providerName → proxyAddr
func (m *EgressManager) AnalyzeEgressSharing(proxyMap map[string]string) []EgressSharingResult {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Group by group
	groups := make(map[string][]string)
	for provider, group := range m.rotationMap {
		groups[group] = append(groups[group], provider)
	}

	var results []EgressSharingResult
	for group, providers := range groups {
		if len(providers) < 2 {
			continue
		}

		proxyIPs := make(map[string]string)
		ipToProviders := make(map[string][]string)

		for _, provider := range providers {
			proxyAddr := proxyMap[provider]
			if entry, ok := m.cache[proxyAddr]; ok {
				proxyIPs[provider] = entry.IP
				ipToProviders[entry.IP] = append(ipToProviders[entry.IP], provider)
			}
		}

		shared := false
		var sharedIPs []string
		for ip, provs := range ipToProviders {
			if len(provs) > 1 {
				shared = true
				sharedIPs = append(sharedIPs, ip)
			}
		}

		if shared {
			results = append(results, EgressSharingResult{
				Group:     group,
				Providers: providers,
				ProxyIPs:  proxyIPs,
				Shared:    true,
				SharedIPs: sharedIPs,
			})
		}
	}

	return results
}

// WarmEgressIP warms up the egress IP cache (fire-and-forget).
func (m *EgressManager) WarmEgressIP(proxyAddr string) {
	go func() {
		_, _ = m.DetectEgressIP(proxyAddr)
	}()
}

// ClearCache clears all caches.
func (m *EgressManager) ClearCache() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache = make(map[string]*egressEntry)
}

// CacheStats returns cache statistics.
func (m *EgressManager) CacheStats() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.cache)
}
