package providers

import (
	"testing"
	"time"
)

func TestCircuitBreakerOpensAfterThreshold(t *testing.T) {
	cb := NewCircuitBreaker(2, 50*time.Millisecond)

	if !cb.Allow() {
		t.Fatal("breaker should allow before any failures")
	}
	if cb.State() != "closed" {
		t.Fatalf("state = %s, want closed", cb.State())
	}

	cb.RecordFailure()
	if cb.State() != "closed" {
		t.Fatalf("state after 1 failure = %s, want closed", cb.State())
	}
	if !cb.Allow() {
		t.Fatal("breaker should still allow below threshold")
	}

	cb.RecordFailure()
	if cb.State() != "open" {
		t.Fatalf("state after reaching threshold = %s, want open", cb.State())
	}
	if cb.Allow() {
		t.Fatal("open breaker must reject requests during reset window")
	}
}

func TestCircuitBreakerRecoversAfterTimeout(t *testing.T) {
	cb := NewCircuitBreaker(1, 40*time.Millisecond)
	cb.RecordFailure()
	if cb.Allow() {
		t.Fatal("should be open right after failure")
	}

	time.Sleep(60 * time.Millisecond)
	if !cb.Allow() {
		t.Fatal("should allow after reset timeout")
	}
	// Allow() resets the counter after the timeout
	if cb.State() != "closed" {
		t.Fatalf("state after reset = %s, want closed", cb.State())
	}
}

func TestCircuitBreakerHalfOpenState(t *testing.T) {
	cb := NewCircuitBreaker(1, 40*time.Millisecond)
	cb.RecordFailure()
	time.Sleep(60 * time.Millisecond)
	// When Allow is not called (no reset), the count still exceeds the threshold but the window has passed → half-open
	if cb.State() != "half-open" {
		t.Fatalf("state = %s, want half-open", cb.State())
	}
}

func TestCircuitBreakerRecordSuccessResets(t *testing.T) {
	cb := NewCircuitBreaker(3, time.Minute)
	cb.RecordFailure()
	cb.RecordFailure()
	cb.RecordSuccess()
	if cb.State() != "closed" {
		t.Fatalf("state after success = %s, want closed", cb.State())
	}
	// The counter has been reset; two more failures still stay below the threshold
	cb.RecordFailure()
	cb.RecordFailure()
	if cb.State() != "closed" {
		t.Fatalf("state = %s, want closed after reset + 2 failures", cb.State())
	}
}
