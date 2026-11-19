package tls

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// FingerprintProfile represents a TLS fingerprint spoofing configuration.
type FingerprintProfile struct {
	Name       string // "chrome_124" / "firefox_120"
	ClientSpec ClientHelloSpec
}

// ClientHelloSpec describes ClientHello fingerprint parameters (a simplified model that can be wired to utls).
type ClientHelloSpec struct {
	Browser      string
	OS           string
	MinVersion   uint16
	MaxVersion   uint16
	CipherSuites []uint16
}

// Preset profile — Chrome 124
var Chrome124 = FingerprintProfile{
	Name: "chrome_124",
	ClientSpec: ClientHelloSpec{
		Browser:    "chrome",
		OS:         "macos",
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
		CipherSuites: []uint16{
			tls.TLS_AES_128_GCM_SHA256,
			tls.TLS_AES_256_GCM_SHA384,
			tls.TLS_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
	},
}

// Preset profile — Firefox 120
var Firefox120 = FingerprintProfile{
	Name: "firefox_120",
	ClientSpec: ClientHelloSpec{
		Browser:    "firefox",
		OS:         "macos",
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
		CipherSuites: []uint16{
			tls.TLS_AES_128_GCM_SHA256,
			tls.TLS_CHACHA20_POLY1305_SHA256,
			tls.TLS_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		},
	},
}

// FingerprintManager manages profile selection for TLS fingerprint spoofing and HTTP client creation.
type FingerprintManager struct {
	mu       sync.RWMutex
	profile  FingerprintProfile
	breaker  *CircuitBreaker
	proxyURL string // Optional proxy address
}

// NewFingerprintManager creates a manager for the given profile.
func NewFingerprintManager(profile FingerprintProfile) *FingerprintManager {
	return &FingerprintManager{
		profile: profile,
		breaker: NewCircuitBreaker(3, 30*time.Second, 600*time.Second),
	}
}

// SetProfile switches the TLS fingerprint profile.
func (m *FingerprintManager) SetProfile(profile FingerprintProfile) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profile = profile
}

// GetProfile returns the current profile.
func (m *FingerprintManager) GetProfile() FingerprintProfile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.profile
}

// SetProxy sets an optional proxy address.
func (m *FingerprintManager) SetProxy(proxyURL string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.proxyURL = proxyURL
}

// NewHTTPClient creates an *http.Client using the current profile.
// It returns an error if the circuit breaker is open.
func (m *FingerprintManager) NewHTTPClient(timeout time.Duration) (*http.Client, error) {
	if !m.breaker.Allow() {
		return nil, fmt.Errorf("circuit breaker open: %s", m.breaker.State())
	}

	m.mu.RLock()
	profile := m.profile
	proxyURL := m.proxyURL
	m.mu.RUnlock()

	tlsConfig := &tls.Config{
		MinVersion:         profile.ClientSpec.MinVersion,
		MaxVersion:         profile.ClientSpec.MaxVersion,
		CipherSuites:       profile.ClientSpec.CipherSuites,
		InsecureSkipVerify: false,
	}

	transport := &http.Transport{
		TLSClientConfig:    tlsConfig,
		ForceAttemptHTTP2:  true,
		DisableCompression: false,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	if proxyURL != "" {
		if u, err := url.Parse(proxyURL); err == nil {
			transport.Proxy = http.ProxyURL(u)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}, nil
}

// RecordSuccess records a successful request (resets the breaker).
func (m *FingerprintManager) RecordSuccess() {
	m.breaker.RecordSuccess()
}

// RecordFailure records a failed request (may trip the breaker).
func (m *FingerprintManager) RecordFailure() {
	m.breaker.RecordFailure()
}

// BreakerState returns a description of the breaker state.
func (m *FingerprintManager) BreakerState() string {
	return m.breaker.State()
}
