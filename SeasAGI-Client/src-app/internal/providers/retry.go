package providers

import (
	"sync"
	"time"
)

type CircuitBreaker struct {
	mu           sync.Mutex
	failures     int
	maxFailures  int
	openUntil    time.Time
	resetTimeout time.Duration
}

func NewCircuitBreaker(maxFailures int, resetTimeout time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
	}
}

func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.failures >= cb.maxFailures {
		if time.Now().Before(cb.openUntil) {
			return false
		}
		cb.failures = 0
	}
	return true
}

func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.failures++
	if cb.failures >= cb.maxFailures {
		cb.openUntil = time.Now().Add(cb.resetTimeout)
	}
}

func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failures = 0
}

// Snapshot returns the current state and the remaining cooldown seconds, so the diagnostics page can show the real breaker state.
func (cb *CircuitBreaker) Snapshot() (state string, cooldownSec int64) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.failures >= cb.maxFailures {
		if time.Now().Before(cb.openUntil) {
			return "open", int64(time.Until(cb.openUntil).Round(time.Second) / time.Second)
		}
		return "half-open", 0
	}
	return "closed", 0
}

func (cb *CircuitBreaker) State() string {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.failures >= cb.maxFailures && time.Now().Before(cb.openUntil) {
		return "open"
	}
	if cb.failures >= cb.maxFailures {
		return "half-open"
	}
	return "closed"
}
