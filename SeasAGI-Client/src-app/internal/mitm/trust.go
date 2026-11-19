package mitm

// NewTrustInstaller returns the platform implementation of TrustInstaller based on build tags.
// The three platform files (trust_darwin.go / trust_linux.go / trust_windows.go) each define newPlatformTrustInstaller().
// This file defines the NewTrustInstaller common entry point plus the noop fallback for unsupported platforms.

// noopTrustInstaller is the no-op default implementation, used on unsupported platforms or in test environments.
type noopTrustInstaller struct{}

func (n *noopTrustInstaller) Install(caPEM []byte) error { return nil }
func (n *noopTrustInstaller) Uninstall() error           { return nil }
func (n *noopTrustInstaller) IsInstalled() (bool, error) { return false, nil }
