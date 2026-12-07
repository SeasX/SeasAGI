package mitm

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

const (
	// defaultProxyHost is the proxy listen address (loopback only). The intercepted SDKs and the gateway
	// all run on the same machine; binding to loopback avoids exposing an "uncontrolled forwarding proxy" to the LAN (security fix).
	defaultProxyHost = "127.0.0.1"
	// defaultProxyPort is the MITM proxy listen port, which is also the port written to the system proxy.
	defaultProxyPort = 8080
)

// Manager orchestrates starting and stopping the MITM lifecycle, ensuring rollback in reverse order on failure.
type Manager struct {
	mu           sync.Mutex
	state        State
	ca           *CertificateAuthority
	proxy        *Proxy
	rules        *Rules
	trust        TrustInstaller    // injected in Phase A2, nil in A1
	sysProxy     SystemProxySetter // injected in Phase A2, nil in A1
	status       Status
	proxyAddr    string
	interceptLog InterceptLogger
	healthProbe  *HealthProbe
	healthCancel context.CancelFunc
}

// isOwnProxyAddr determines whether current points to the address actually listened on by this client's MITM proxy.
// Used to distinguish "the system proxy written by SeasAGI itself" from "the user's own proxy configuration", avoiding clearing the latter by mistake.
func (m *Manager) isOwnProxyAddr(current string) bool {
	current = strings.TrimSpace(current)
	if current == "" {
		return false
	}
	host, port, err := net.SplitHostPort(current)
	if err != nil {
		return false
	}
	_, wantPort, err := net.SplitHostPort(m.proxyAddr)
	if err != nil {
		return false
	}
	if port != wantPort {
		return false
	}
	switch strings.ToLower(host) {
	case "", "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// NewManager creates a Manager instance. gatewayURL is the local gateway address (e.g. http://127.0.0.1:4318).
func NewManager(ca *CertificateAuthority, rules *Rules, gatewayURL string) *Manager {
	return NewManagerWithPort(ca, rules, gatewayURL, defaultProxyPort)
}

// NewManagerWithPort creates a Manager with the specified port; the production path fixes defaultProxyPort,
// while the explicit port makes it easy for concurrent tests to use distinct listen addresses.
func NewManagerWithPort(ca *CertificateAuthority, rules *Rules, gatewayURL string, port int) *Manager {
	interceptLog := NewInterceptLogger(200)
	addr := fmt.Sprintf("%s:%d", defaultProxyHost, port)
	return &Manager{
		state:        StateStopped,
		ca:           ca,
		rules:        rules,
		proxyAddr:    addr,
		proxy:        NewProxy(addr, ca, rules, gatewayURL, interceptLog),
		interceptLog: interceptLog,
		status: Status{
			State:      StateStopped,
			ProxyPort:  port,
			RulesCount: rules.Count(),
		},
	}
}

// SetInterceptNotifier sets the callback triggered on the first interception of a source tool (P3-23 tray notification).
func (m *Manager) SetInterceptNotifier(fn func(target, host string)) {
	if m.proxy != nil {
		m.proxy.SetInterceptNotifier(fn)
	}
}

// Start starts step by step in StartupStep order. If any step fails, it rolls back the completed
// steps in reverse order and returns the concrete error so the caller (frontend) can see the real failure cause.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Idempotent: already running, return directly
	if m.state == StateRunning {
		return nil
	}

	// Refresh the baseline domains (vendor APIs + supported targets, including enterprise dynamic ones),
	// then load user-added/removed entries. The merge of the two is the interception list for this run.
	m.rules.SetBase(DefaultBaseDomains())
	if err := m.rules.Load(); err != nil {
		logging.Warningf("mitm: load persisted rules failed: %v", err)
	}

	// Residual system proxy cleanup (crash recovery scenario):
	// Only clear it when the current system proxy actually points to this client, to avoid clearing the user's own proxy config by mistake.
	if m.sysProxy != nil {
		if active, _ := m.sysProxy.IsActive(); active {
			cur, cerr := m.sysProxy.CurrentAddr()
			if cerr == nil && m.isOwnProxyAddr(cur) {
				logging.Infof("mitm: detected residual SeasAGI system proxy (%s), clearing before start", cur)
				_ = m.sysProxy.Clear()
			} else {
				logging.Warningf("mitm: system proxy is active but not owned by SeasAGI (%s), leaving it untouched", cur)
			}
		}
	}

	m.state = StateStarting
	m.status.State = StateStarting
	m.status.LastError = ""

	// Step 1: CA
	if m.ca == nil {
		werr := fmt.Errorf("CA not initialized")
		m.failWith(werr)
		return werr
	}
	if err := m.ca.EnsureCA(); err != nil {
		m.rollback([]string{"ca"})
		werr := fmt.Errorf("CA init: %w", err)
		m.failWith(werr)
		return werr
	}
	// The CA has been generated locally (this does not mean it is trusted by the system).
	m.status.CAInstalled = true
	m.status.CATrusted = false

	// Step 2: Trust (if injected)
	if m.trust != nil {
		caPEM, err := m.ca.PEMBytes()
		if err != nil {
			m.rollback([]string{"ca"})
			werr := fmt.Errorf("export CA PEM: %w", err)
			m.failWith(werr)
			return werr
		}
		if err := m.trust.Install(caPEM); err != nil {
			m.rollback([]string{"ca"})
			werr := fmt.Errorf("install CA trust: %w", err)
			m.failWith(werr)
			return werr
		}
		if ok, err := m.trust.IsInstalled(); err == nil && !ok {
			m.rollback([]string{"ca"})
			werr := fmt.Errorf("CA trust installed but not verifiable")
			m.failWith(werr)
			return werr
		}
		m.status.CATrusted = true
	}

	// Step 3: Proxy
	if err := m.proxy.Start(ctx); err != nil {
		m.rollback([]string{"trust", "ca"})
		werr := fmt.Errorf("start proxy: %w", err)
		m.failWith(werr)
		return werr
	}

	// Step 4: SystemProxy (if injected)
	if m.sysProxy != nil {
		if !m.proxy.IsHealthy() {
			m.rollback([]string{"proxy", "trust", "ca"})
			werr := fmt.Errorf("proxy not healthy after start")
			m.failWith(werr)
			return werr
		}
		if err := m.sysProxy.Set(m.proxyAddr); err != nil {
			m.rollback([]string{"proxy", "trust", "ca"})
			werr := fmt.Errorf("set system proxy: %w", err)
			m.failWith(werr)
			return werr
		}
		m.status.SystemProxy = true
		m.status.SystemProxyOwned = true
	}

	m.state = StateRunning
	m.status.State = StateRunning
	m.status.RulesCount = m.rules.Count()

	// Start the health probe goroutine
	healthCtx, healthCancel := context.WithCancel(context.Background())
	m.healthCancel = healthCancel
	m.healthProbe = NewHealthProbe(m.proxy, 10*time.Second, func() {
		logging.Warning("mitm: proxy unhealthy, auto-stopping")
		_ = m.Stop()
	})
	go m.healthProbe.Run(healthCtx)

	return nil
}

// Stop stops all components in reverse order. Idempotent.
func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == StateStopped {
		return nil
	}

	m.state = StateStopping
	m.status.State = StateStopping

	// Stop the health probe
	if m.healthCancel != nil {
		m.healthCancel()
		m.healthCancel = nil
	}
	m.healthProbe = nil

	// Stop in reverse order
	// Only clear the system proxy pointing to this client, to avoid clearing a proxy the user configured manually later.
	if m.sysProxy != nil {
		cur, cerr := m.sysProxy.CurrentAddr()
		if cerr == nil && m.isOwnProxyAddr(cur) {
			_ = m.sysProxy.Clear()
		} else {
			logging.Warningf("mitm: system proxy not owned by SeasAGI (%s), not clearing on stop", cur)
		}
		m.status.SystemProxy = false
		m.status.SystemProxyOwned = false
	}

	if m.proxy != nil {
		_ = m.proxy.Stop()
	}

	// Keep CA trust (do not uninstall, to avoid repeated install/uninstall)
	m.ca.Cleanup()

	m.state = StateStopped
	m.status.State = StateStopped
	return nil
}

// GetStatus returns a snapshot of the current runtime status.
func (m *Manager) GetStatus() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// GetRules returns the current list of intercepted domains.
func (m *Manager) GetRules() []string {
	return m.rules.List()
}

// AddRule dynamically adds an intercepted domain and persists the user's change.
func (m *Manager) AddRule(domain string) error {
	m.mu.Lock()
	m.rules.Add(domain)
	m.status.RulesCount = m.rules.Count()
	m.mu.Unlock()
	if err := m.rules.Save(); err != nil {
		logging.Warningf("mitm: persist rules failed: %v", err)
		return err
	}
	return nil
}

// RemoveRule dynamically removes an intercepted domain and persists the user's change.
func (m *Manager) RemoveRule(domain string) error {
	m.mu.Lock()
	m.rules.Remove(domain)
	m.status.RulesCount = m.rules.Count()
	m.mu.Unlock()
	if err := m.rules.Save(); err != nil {
		logging.Warningf("mitm: persist rules failed: %v", err)
		return err
	}
	return nil
}

// SetTrustInstaller injects the CA trust installer.
func (m *Manager) SetTrustInstaller(ti TrustInstaller) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.trust = ti
}

// SetAccessToken sets the local gateway access token injected when forwarding intercepted requests.
func (m *Manager) SetAccessToken(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proxy != nil {
		m.proxy.SetAccessToken(token)
	}
}

// SetSystemProxySetter injects the system proxy setter.
func (m *Manager) SetSystemProxySetter(sps SystemProxySetter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sysProxy = sps
}

// GetRecentIntercepts returns the most recent n interception log entries.
func (m *Manager) GetRecentIntercepts(n int) []InterceptEntry {
	if m.interceptLog == nil {
		return nil
	}
	return m.interceptLog.Recent(n)
}

// CertPool returns the MITM CA certificate pool, used by clients to verify leaf certificates issued by the MITM.
func (m *Manager) CertPool() *x509.CertPool {
	if m.ca == nil {
		return nil
	}
	return m.ca.CertPool()
}

// CACert returns the MITM CA certificate object (for merging into the system root cert pool, so certificate chains still verify for non-intercepted domains during tests).
func (m *Manager) CACert() *x509.Certificate {
	if m.ca == nil {
		return nil
	}
	return m.ca.CACert()
}

// failWith records the error and sets the state to error.
func (m *Manager) failWith(err error) {
	m.state = StateError
	m.status.State = StateError
	m.status.LastError = err.Error()
}

// rollback rolls back the specified steps in reverse order (from last to first).
func (m *Manager) rollback(steps []string) {
	for i := len(steps) - 1; i >= 0; i-- {
		switch steps[i] {
		case "system_proxy":
			if m.sysProxy != nil {
				_ = m.sysProxy.Clear()
				m.status.SystemProxy = false
			}
		case "proxy":
			if m.proxy != nil {
				_ = m.proxy.Stop()
			}
		case "trust":
			if m.trust != nil {
				_ = m.trust.Uninstall()
			}
		case "ca":
			m.ca.Cleanup()
			m.status.CAInstalled = false
		}
	}
}
