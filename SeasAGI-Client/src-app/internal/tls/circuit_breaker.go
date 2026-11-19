package tls

import (
	"fmt"
	"sync"
	"time"
)

// BreakerState is the circuit breaker state type.
type BreakerState int

const (
	BreakerClosed   BreakerState = iota // Normal, requests allowed
	BreakerOpen                         // Open, requests rejected
	BreakerHalfOpen                     // Half-open, probing allowed
)

// CircuitBreaker is a simple circuit breaker implementation.
// After maxFailures consecutive failures it trips open, with the cooldown growing exponentially from minCooldown to maxCooldown.
type CircuitBreaker struct {
	mu              sync.Mutex
	state           BreakerState
	failureCount    int
	maxFailures     int
	minCooldown     time.Duration
	maxCooldown     time.Duration
	currentCooldown time.Duration
	openUntil       time.Time
}

// NewCircuitBreaker creates a circuit breaker.
func NewCircuitBreaker(maxFailures int, minCooldown, maxCooldown time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		state:           BreakerClosed,
		maxFailures:     maxFailures,
		minCooldown:     minCooldown,
		maxCooldown:     maxCooldown,
		currentCooldown: minCooldown,
	}
}

// Allow reports whether a request is allowed through.
func (cb *CircuitBreaker) Allow() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case BreakerClosed:
		return true
	case BreakerOpen:
		if time.Now().After(cb.openUntil) {
			cb.state = BreakerHalfOpen
			return true
		}
		return false
	case BreakerHalfOpen:
		return true
	default:
		return true
	}
}

// RecordSuccess records a success and resets the breaker.
func (cb *CircuitBreaker) RecordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failureCount = 0
	cb.state = BreakerClosed
	cb.currentCooldown = cb.minCooldown
}

// RecordFailure records a failure, possibly tripping the breaker open.
func (cb *CircuitBreaker) RecordFailure() {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	cb.failureCount++

	if cb.state == BreakerHalfOpen {
		// Failure in half-open state trips the breaker open again
		cb.trip()
		return
	}

	if cb.failureCount >= cb.maxFailures {
		cb.trip()
	}
}

// trip opens the breaker and computes the cooldown (exponential backoff).
func (cb *CircuitBreaker) trip() {
	cb.state = BreakerOpen
	cb.failureCount = 0 // Reset the failure count so the next cycle starts from 0
	// Set the open duration using the current cooldown
	cb.openUntil = time.Now().Add(cb.currentCooldown)
	// Exponential backoff: double on the next trip, capped at maxCooldown
	if cb.currentCooldown < cb.maxCooldown {
		cb.currentCooldown *= 2
		if cb.currentCooldown > cb.maxCooldown {
			cb.currentCooldown = cb.maxCooldown
		}
	}
}

// State returns a description of the current state.
func (cb *CircuitBreaker) State() string {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	switch cb.state {
	case BreakerClosed:
		return "closed"
	case BreakerOpen:
		return fmt.Sprintf("open (retry in %v)", time.Until(cb.openUntil).Round(time.Second))
	case BreakerHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// FailureCount returns the current consecutive failure count.
func (cb *CircuitBreaker) FailureCount() int {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.failureCount
}

// CurrentCooldown returns the current cooldown.
func (cb *CircuitBreaker) CurrentCooldown() time.Duration {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	return cb.currentCooldown
}
