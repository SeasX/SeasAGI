package providers

import (
	"sync"
	"time"
)

// defaultProbeLease bounds how long a half-open probe may hold the single probe slot. Callers always
// settle the probe (success, failure or ReleaseProbe); the lease only protects against a leaked slot
// keeping a recovered channel blocked forever.
const defaultProbeLease = 5 * time.Minute

type CircuitBreaker struct {
	mu           sync.Mutex
	failures     int
	maxFailures  int
	openUntil    time.Time
	resetTimeout time.Duration
	// probing marks that one half-open probe request is in flight (see TryAcquire).
	probing    bool
	probeSince time.Time
	probeLease time.Duration
}

func NewCircuitBreaker(maxFailures int, resetTimeout time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
		probeLease:   defaultProbeLease,
	}
}

// TryAcquire is the probe-aware admission check used by the gateway.
//
//   - closed: every request is allowed (probe=false);
//   - open (inside the reset window): every request is rejected;
//   - half-open (reset window elapsed): exactly one request is admitted as the recovery probe
//     (probe=true); concurrent requests are rejected until the probe settles, so a recovering
//     channel is not stampeded by every waiting request at once.
//
// A caller that receives probe=true must settle it with RecordSuccess, RecordProbeFailure or
// ReleaseProbe (when the attempt produced no verdict, e.g. client cancellation).
func (cb *CircuitBreaker) TryAcquire() (allowed bool, probe bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.failures < cb.maxFailures {
		return true, false
	}
	now := time.Now()
	if now.Before(cb.openUntil) {
		return false, false
	}
	if cb.probing && now.Sub(cb.probeSince) < cb.probeLease {
		return false, false
	}
	cb.probing = true
	cb.probeSince = now
	return true, true
}

// RecordProbeFailure settles a failed half-open probe: the breaker re-opens for a full reset window.
func (cb *CircuitBreaker) RecordProbeFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.probing = false
	cb.failures++
	if cb.failures < cb.maxFailures {
		cb.failures = cb.maxFailures
	}
	cb.openUntil = time.Now().Add(cb.resetTimeout)
}

// ReleaseProbe returns the probe slot without a verdict (client canceled, request-level error, local
// limit), letting the next request probe the channel.
func (cb *CircuitBreaker) ReleaseProbe() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.probing = false
}

// NextAttemptAt reports when the breaker will admit a request again. ok=false means it is admitting
// requests now (closed) or the time is unknown (a half-open probe is in flight).
func (cb *CircuitBreaker) NextAttemptAt() (time.Time, bool) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.failures < cb.maxFailures {
		return time.Time{}, false
	}
	if time.Now().Before(cb.openUntil) {
		return cb.openUntil, true
	}
	return time.Time{}, false
}

// Allow is the legacy admission check: once the reset window elapses it closes the breaker and admits
// every request. The gateway uses TryAcquire instead, which admits a single half-open probe.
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
	cb.probing = false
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
