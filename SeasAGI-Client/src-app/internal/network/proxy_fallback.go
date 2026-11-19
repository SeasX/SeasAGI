//go:build !darwin && !linux && !windows

package network

// NewSystemProxySetter returns the noop implementation on unsupported platforms.
func NewSystemProxySetter() interface {
	Set(addr string) error
	Clear() error
	IsActive() (bool, error)
	CurrentAddr() (string, error)
} {
	return &noopProxySetter{}
}
