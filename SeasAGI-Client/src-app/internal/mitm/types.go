// Package mitm provides MITM transparent proxy capabilities, intercepting AI API traffic via locally issued domain certificates from a local CA and forwarding it to the local gateway.
// This file defines the package-wide shared types and interface skeletons (Phase A0); concrete implementations are added in later phases.
package mitm

import "time"

// State represents the MITM runtime state machine.
type State string

const (
	StateStopped  State = "stopped"
	StateStarting State = "starting"
	StateRunning  State = "running"
	StateStopping State = "stopping"
	StateError    State = "error"
)

// Status is the externally exposed runtime status snapshot, which can be JSON-serialized and passed to the frontend.
type Status struct {
	State State `json:"state"`
	// ProxyPort is the local MITM proxy listen port.
	ProxyPort int `json:"proxy_port"`
	// CAInstalled indicates the local CA (ca.pem / ca-key.pem) has been generated or loaded successfully.
	// Note: it does not mean the CA is trusted by the operating system; see CATrusted for that.
	CAInstalled bool `json:"ca_installed"`
	// CATrusted indicates the CA has been successfully installed into the system trust store and passes trust verification.
	CATrusted bool `json:"ca_trusted"`
	// RulesCount is the number of currently effective intercepted domains.
	RulesCount int `json:"rules_count"`
	// SystemProxy indicates SeasAGI has successfully set the system proxy to point to the local MITM.
	SystemProxy bool `json:"system_proxy"`
	// SystemProxyOwned indicates whether the currently effective system proxy points to this client (used to distinguish the user's own proxy).
	SystemProxyOwned bool   `json:"system_proxy_owned"`
	LastError        string `json:"last_error,omitempty"`
}

// InterceptEntry is a single interception log record.
type InterceptEntry struct {
	Time        time.Time `json:"time"`
	Method      string    `json:"method"`
	Host        string    `json:"host"`
	Path        string    `json:"path"`
	Status      int       `json:"status"`
	Intercepted bool      `json:"intercepted"`
	DurationMs  float64   `json:"duration_ms"`
}

// StartupStep defines the startup step order (start in forward order, roll back in reverse order).
var StartupStep = []string{"ca", "trust", "proxy", "system_proxy"}

// TrustInstaller is the abstraction for installing CA certificate trust. Phase A2 provides implementations for three platforms.
type TrustInstaller interface {
	Install(caPEM []byte) error
	Uninstall() error
	IsInstalled() (bool, error)
}

// SystemProxySetter is the abstraction for setting the system proxy.
// Note: this interface is defined in the mitm package; implementations in the network package do not need to import the mitm package (Go implicit interfaces).
type SystemProxySetter interface {
	Set(addr string) error
	Clear() error
	IsActive() (bool, error)
	// CurrentAddr returns the currently effective system proxy address (host:port).
	// When not enabled or unreadable, it returns an empty string, so the caller can distinguish "this client's proxy" from
	// "the user's own proxy" and avoid clearing the user's config by mistake.
	CurrentAddr() (string, error)
}

// InterceptLogger is the abstraction for interception logging. Phase A4 provides a ring buffer implementation.
type InterceptLogger interface {
	Log(entry InterceptEntry)
	Recent(n int) []InterceptEntry
}
