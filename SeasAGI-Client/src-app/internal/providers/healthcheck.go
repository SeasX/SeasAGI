package providers

import (
	"context"
	"sync"
	"time"
)

type channelHealthState struct {
	consecutiveFailures int
	lastResult          string
	lastCheck           time.Time
}

type HealthChecker struct {
	mu            sync.Mutex
	listFn        func() []HealthChannelInfo
	updateFn      func(channelID, health string) error
	states        map[string]*channelHealthState
	maxFailures   int
	checkInterval time.Duration
	stopCh        chan struct{}
	stopOnce      sync.Once
}

type HealthChannelInfo struct {
	ChannelID    string
	ChannelType  string
	ProviderType string
	BaseURL      string
	APIKey       string
	Enabled      bool
	HealthStatus string
}

func NewHealthChecker(listFn func() []HealthChannelInfo, updateFn func(channelID, health string) error) *HealthChecker {
	return &HealthChecker{
		listFn:        listFn,
		updateFn:      updateFn,
		states:        make(map[string]*channelHealthState),
		maxFailures:   3,
		checkInterval: 5 * time.Minute,
		stopCh:        make(chan struct{}),
	}
}

func (hc *HealthChecker) Start(ctx context.Context) {
	hc.runOnce()

	for {
		// Re-read the check interval each round so SetCheckInterval takes effect at runtime (previously the ticker was created only once at startup).
		timer := time.NewTimer(hc.currentInterval())
		select {
		case <-timer.C:
			hc.runOnce()
		case <-ctx.Done():
			timer.Stop()
			return
		case <-hc.stopCh:
			timer.Stop()
			return
		}
	}
}

// currentInterval returns the current check interval (guarded by a lock to avoid racing with SetCheckInterval).
func (hc *HealthChecker) currentInterval() time.Duration {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if hc.checkInterval <= 0 {
		return 5 * time.Minute
	}
	return hc.checkInterval
}

func (hc *HealthChecker) Stop() {
	hc.stopOnce.Do(func() {
		close(hc.stopCh)
	})
}

// runOnce probes all enabled channels concurrently.
// When probing serially, a single round can exceed the check interval once there are many channels; 4 concurrent workers bound the round duration.
func (hc *HealthChecker) runOnce() {
	channels := hc.listFn()
	if len(channels) == 0 {
		return
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		wg.Add(1)
		go func(ch HealthChannelInfo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			hc.checkAndRecord(ch)
		}(ch)
	}
	wg.Wait()
}

// checkAndRecord probes a single channel and updates its state.
// updateFn is called after releasing the lock: persisting config is slow, and holding the lock during it would block reads such as GetChannelState.
func (hc *HealthChecker) checkAndRecord(ch HealthChannelInfo) {
	healthy := hc.checkChannel(ch)

	hc.mu.Lock()
	state, exists := hc.states[ch.ChannelID]
	if !exists {
		state = &channelHealthState{}
		hc.states[ch.ChannelID] = state
	}
	state.lastCheck = time.Now()

	newHealth := ""
	if healthy {
		state.consecutiveFailures = 0
		state.lastResult = "healthy"
		if ch.HealthStatus != "healthy" {
			newHealth = "healthy"
		}
	} else {
		state.consecutiveFailures++
		state.lastResult = "unhealthy"
		if state.consecutiveFailures >= hc.maxFailures && ch.HealthStatus != "unhealthy" {
			newHealth = "unhealthy"
		}
	}
	hc.mu.Unlock()

	if newHealth != "" {
		_ = hc.updateFn(ch.ChannelID, newHealth)
	}
}

func (hc *HealthChecker) checkChannel(ch HealthChannelInfo) bool {
	cfg := ProviderConfig{
		ChannelType:  ch.ChannelType,
		ProviderType: ch.ProviderType,
		BaseURL:      ch.BaseURL,
		APIKey:       ch.APIKey,
	}

	adapter := ResolveExecutor(&cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	result, err := adapter.ListModels(ctx, &cfg)
	if err != nil {
		return false
	}
	return len(result) > 0
}

func (hc *HealthChecker) GetChannelState(channelID string) (consecutiveFailures int, lastResult string, lastCheck time.Time) {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	state, exists := hc.states[channelID]
	if !exists {
		return 0, "", time.Time{}
	}
	return state.consecutiveFailures, state.lastResult, state.lastCheck
}

func (hc *HealthChecker) GetAllStates() map[string]int {
	hc.mu.Lock()
	defer hc.mu.Unlock()

	states := make(map[string]int)
	for id, state := range hc.states {
		states[id] = state.consecutiveFailures
	}
	return states
}

// HealthStateSnapshot is a snapshot of a single channel's state held by the health checker (for the diagnostics page).
type HealthStateSnapshot struct {
	ChannelID           string    `json:"channel_id"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	LastResult          string    `json:"last_result"`
	LastCheck           time.Time `json:"last_check"`
}

// Snapshot returns health check state snapshots for all channels.
func (hc *HealthChecker) Snapshot() []HealthStateSnapshot {
	hc.mu.Lock()
	defer hc.mu.Unlock()

	out := make([]HealthStateSnapshot, 0, len(hc.states))
	for id, state := range hc.states {
		out = append(out, HealthStateSnapshot{
			ChannelID:           id,
			ConsecutiveFailures: state.consecutiveFailures,
			LastResult:          state.lastResult,
			LastCheck:           state.lastCheck,
		})
	}
	return out
}

func (hc *HealthChecker) SetCheckInterval(d time.Duration) {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if d > 0 {
		hc.checkInterval = d
	}
}

func (hc *HealthChecker) SetMaxFailures(n int) {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if n > 0 {
		hc.maxFailures = n
	}
}
