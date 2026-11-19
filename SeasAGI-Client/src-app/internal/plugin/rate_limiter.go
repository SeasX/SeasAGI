package plugin

import (
	"sync"
	"time"
)

// RateLimiter is a per-plugin rate limiter.
type RateLimiter struct {
	mu       sync.Mutex
	maxCount int
	windowMs int64
	states   map[string]*rateLimitState
}

type rateLimitState struct {
	count       int
	windowStart int64 // unix milliseconds
}

// NewRateLimiter creates a rate limiter.
// maxCount is the maximum number of calls per window, windowMs is the window size in milliseconds.
func NewRateLimiter(maxCount, windowMs int) *RateLimiter {
	return &RateLimiter{
		maxCount: maxCount,
		windowMs: int64(windowMs),
		states:   make(map[string]*rateLimitState),
	}
}

// IsRateLimited checks whether the plugin is rate limited. If not rate limited, the counter is incremented.
func (rl *RateLimiter) IsRateLimited(pluginName string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now().UnixMilli()
	state, ok := rl.states[pluginName]

	if !ok || now-state.windowStart >= rl.windowMs {
		// New window
		rl.states[pluginName] = &rateLimitState{
			count:       1,
			windowStart: now,
		}
		return false
	}

	state.count++
	if state.count > rl.maxCount {
		return true
	}
	return false
}

// Reset resets the rate limit state for the given plugin.
func (rl *RateLimiter) Reset(pluginName string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.states, pluginName)
}

// ResetAll resets all rate limit states.
func (rl *RateLimiter) ResetAll() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.states = make(map[string]*rateLimitState)
}
