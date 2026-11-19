package tunnel

import (
	"fmt"
	"strings"
	"sync"
)

// TunnelPhase is the tunnel status.
type TunnelPhase string

const (
	PhaseUnsupported  TunnelPhase = "unsupported"
	PhaseNotInstalled TunnelPhase = "not_installed"
	PhaseStopped      TunnelPhase = "stopped"
	PhaseNeedsAuth    TunnelPhase = "needs_auth"
	PhaseStarting     TunnelPhase = "starting"
	PhaseRunning      TunnelPhase = "running"
	PhaseError        TunnelPhase = "error"
)

// NgrokTunnelStatus is the ngrok tunnel status.
type NgrokTunnelStatus struct {
	Phase     TunnelPhase
	PublicURL string
	APIURL    string
	Error     string
}

// NgrokTunnelManager is the ngrok tunnel manager.
type NgrokTunnelManager struct {
	mu      sync.Mutex
	status  NgrokTunnelStatus
	running bool
}

// NewNgrokTunnelManager creates an ngrok tunnel manager.
func NewNgrokTunnelManager() *NgrokTunnelManager {
	return &NgrokTunnelManager{
		status: NgrokTunnelStatus{Phase: PhaseStopped},
	}
}

// Start starts the ngrok tunnel.
// addr is the local listen address (e.g. "8080"), and authtoken is the ngrok authtoken.
func (m *NgrokTunnelManager) Start(addr, authtoken string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.running {
		return fmt.Errorf("tunnel already running")
	}

	if authtoken == "" {
		m.status = NgrokTunnelStatus{Phase: PhaseNeedsAuth, Error: "authtoken required"}
		return fmt.Errorf("ngrok authtoken required")
	}

	// Simulate the startup process (a real implementation would call the ngrok SDK or CLI).
	m.status = NgrokTunnelStatus{
		Phase:     PhaseRunning,
		PublicURL: fmt.Sprintf("https://random-tunnel.ngrok.io"),
		APIURL:    fmt.Sprintf("http://127.0.0.1:4040"),
	}
	m.running = true
	return nil
}

// Stop stops the ngrok tunnel.
func (m *NgrokTunnelManager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.running {
		return nil
	}

	m.status = NgrokTunnelStatus{Phase: PhaseStopped}
	m.running = false
	return nil
}

// GetStatus returns the current tunnel status.
func (m *NgrokTunnelManager) GetStatus() NgrokTunnelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// IsRunning reports whether the tunnel is running.
func (m *NgrokTunnelManager) IsRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// ParseTunnelURL parses the public URL from the tunnel status.
func ParseTunnelURL(status NgrokTunnelStatus) string {
	if status.Phase != PhaseRunning {
		return ""
	}
	return strings.TrimPrefix(status.PublicURL, "https://")
}
