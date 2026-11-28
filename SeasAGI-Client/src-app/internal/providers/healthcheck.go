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
		// 每轮重新读取检查间隔，使 SetCheckInterval 在运行期真正生效（原先 ticker 只在启动时创建一次）。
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

// currentInterval 返回当前检查间隔（读锁保护，避免与 SetCheckInterval 竞争）。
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

// runOnce 并发探测所有启用通道。
// 串行探测时，通道一多单轮耗时就会超过检查间隔；这里用 4 个并发 worker 控制单轮时长。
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

// checkAndRecord 探测单个通道并更新状态。
// updateFn 会在释放锁之后调用：配置写盘较慢，持锁调用会阻塞 GetChannelState 等读操作。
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

// HealthStateSnapshot 是健康检查器持有的单通道状态快照（供诊断页展示）。
type HealthStateSnapshot struct {
	ChannelID           string    `json:"channel_id"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	LastResult          string    `json:"last_result"`
	LastCheck           time.Time `json:"last_check"`
}

// Snapshot 返回所有通道的健康检查状态快照。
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
