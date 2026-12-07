package mitm

import (
	"context"
	"time"
)

// HealthProbe periodically checks whether the Proxy is healthy and triggers a callback when it is not.
type HealthProbe struct {
	proxy       *Proxy
	interval    time.Duration
	onUnhealthy func()
}

// NewHealthProbe creates a health probe. interval is the check interval and onUnhealthy is the callback invoked when unhealthy.
func NewHealthProbe(proxy *Proxy, interval time.Duration, onUnhealthy func()) *HealthProbe {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return &HealthProbe{
		proxy:       proxy,
		interval:    interval,
		onUnhealthy: onUnhealthy,
	}
}

// Run runs the health probe in a goroutine until ctx is canceled.
func (h *HealthProbe) Run(ctx context.Context) {
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()

	// Only 3 consecutive probe failures count as unhealthy: a single TCP dial may time out under high system load or a briefly full connection queue,
	// and triggering the callback immediately would shut down both the MITM proxy and the system proxy, appearing to users as "random network drops".
	const unhealthyThreshold = 3
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if h.proxy.IsHealthy() {
				failures = 0
				continue
			}
			failures++
			if failures < unhealthyThreshold {
				continue
			}
			if h.onUnhealthy != nil {
				h.onUnhealthy()
			}
			return
		}
	}
}
