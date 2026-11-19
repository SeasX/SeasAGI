package mitm

// DNSHijacker is the skeleton of the extension interface for path B (DNS hijacking).
// Phase A5 only defines the interface without an implementation. Path B can be added later by extending this interface.
type DNSHijacker interface {
	// Apply hijacks DNS resolution of the given domains to the specified IP.
	Apply(domains []string, ip string) error
	// Remove removes the DNS hijack configuration.
	Remove() error
	// IsApplied reports whether it is currently active.
	IsApplied() (bool, error)
}
