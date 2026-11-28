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

	// 连续 3 次探测失败才判定不健康：单次 TCP 拨号在系统负载高或连接队列短暂打满时可能超时，
	// 立即回调会把 MITM 代理和系统代理一起关掉，用户侧表现为「随机断网」。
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
