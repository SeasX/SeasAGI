package network

// NewSystemProxySetter returns the platform-specific SystemProxySetter based on build tags.
// The interface is defined in internal/mitm/types.go; the network package implements it
// implicitly (without importing mitm).

// noopProxySetter is the no-op default implementation.
type noopProxySetter struct{}

func (n *noopProxySetter) Set(addr string) error        { return nil }
func (n *noopProxySetter) Clear() error                 { return nil }
func (n *noopProxySetter) IsActive() (bool, error)      { return false, nil }
func (n *noopProxySetter) CurrentAddr() (string, error) { return "", nil }
