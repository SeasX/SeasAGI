package tls

import (
	"testing"
	"time"
)

// TestCircuitBreakerStateTransitions covers the closed/open/half-open description branches of State().
func TestCircuitBreakerStateTransitions(t *testing.T) {
	cb := NewCircuitBreaker(2, 10*time.Millisecond, 100*time.Millisecond)

	if got := cb.State(); got != "closed" {
		t.Fatalf("初始状态应为 closed，实际 %q", got)
	}

	// The breaker opens after two failures
	cb.RecordFailure()
	cb.RecordFailure()
	if got := cb.State(); got == "closed" || got == "half-open" {
		t.Fatalf("失败后状态应为 open，实际 %q", got)
	}
	if cb.Allow() {
		t.Fatal("冷却期内不应放行")
	}

	// After cooldown ends, the first Allow enters half-open
	time.Sleep(15 * time.Millisecond)
	if !cb.Allow() {
		t.Fatal("冷却结束后应进入 half-open 并放行")
	}
	if got := cb.State(); got != "half-open" {
		t.Fatalf("状态应为 half-open，实际 %q", got)
	}
}

// TestCircuitBreakerCooldownCap covers the branch where currentCooldown doubles past maxCooldown and is capped in trip().
func TestCircuitBreakerCooldownCap(t *testing.T) {
	// 50ms * 2 = 100ms > 80ms, should be capped to 80ms
	cb := NewCircuitBreaker(1, 50*time.Millisecond, 80*time.Millisecond)
	cb.RecordFailure()
	if got := cb.CurrentCooldown(); got != 80*time.Millisecond {
		t.Fatalf("冷却时间应被封顶为 80ms，实际 %v", got)
	}
}
