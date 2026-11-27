package proxy

import (
	"net"
	"sync"
	"time"
)

// HealthStatus represents the health status of a proxy.
type HealthStatus struct {
	Addr      string
	Reachable bool
	// ErrorClass buckets the failure reason for canary metrics (MAG-12). Empty
	// when the proxy is reachable.
	ErrorClass NetworkErrorClass
	CheckedAt  time.Time
}

// HealthChecker probes proxy reachability with fast-failing TCP checks.
type HealthChecker struct {
	mu           sync.Mutex
	cache        map[string]*HealthStatus
	healthyTTL   time.Duration
	unhealthyTTL time.Duration
	timeout      time.Duration
	inflight     map[string]bool // Deduplicate concurrent probes
}

// NewHealthChecker creates a health checker.
func NewHealthChecker(timeout, healthyTTL, unhealthyTTL time.Duration) *HealthChecker {
	return &HealthChecker{
		cache:        make(map[string]*HealthStatus),
		healthyTTL:   healthyTTL,
		unhealthyTTL: unhealthyTTL,
		timeout:      timeout,
		inflight:     make(map[string]bool),
	}
}

// IsReachable probes whether the proxy is reachable via a TCP connection.
func (h *HealthChecker) IsReachable(addr string) bool {
	// Check the cache
	h.mu.Lock()
	if status, ok := h.cache[addr]; ok {
		ttl := h.healthyTTL
		if !status.Reachable {
			ttl = h.unhealthyTTL
		}
		if time.Since(status.CheckedAt) < ttl {
			h.mu.Unlock()
			return status.Reachable
		}
	}
	// Deduplicate concurrent probes
	if h.inflight[addr] {
		h.mu.Unlock()
		// Wait for the existing probe to finish; return the cache or false
		if status, ok := h.cache[addr]; ok {
			h.mu.Unlock()
			return status.Reachable
		}
		h.mu.Unlock()
		return false
	}
	h.inflight[addr] = true
	h.mu.Unlock()

	// TCP probe
	reachable := true
	var class NetworkErrorClass
	if err := h.tcpProbe(addr); err != nil {
		reachable = false
		class = ClassifyNetworkError(err)
	}

	h.mu.Lock()
	h.cache[addr] = &HealthStatus{Addr: addr, Reachable: reachable, ErrorClass: class, CheckedAt: time.Now()}
	delete(h.inflight, addr)
	h.mu.Unlock()

	return reachable
}

// tcpProbe performs a TCP connection probe.
func (h *HealthChecker) tcpProbe(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, h.timeout)
	if err != nil {
		return err
	}
	conn.Close()
	return nil
}

// GetAllStatuses returns all cached health statuses.
func (h *HealthChecker) GetAllStatuses() []HealthStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	statuses := make([]HealthStatus, 0, len(h.cache))
	for _, s := range h.cache {
		statuses = append(statuses, *s)
	}
	return statuses
}

// ClearCache clears the health cache.
func (h *HealthChecker) ClearCache() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cache = make(map[string]*HealthStatus)
}
