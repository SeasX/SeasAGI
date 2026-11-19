//go:build !darwin && !linux && !windows

package mitm

// NewTrustInstaller returns a noop implementation on unsupported platforms.
func NewTrustInstaller() TrustInstaller {
	return &noopTrustInstaller{}
}
