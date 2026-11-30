package tls

import (
	"testing"
	"time"
)

// TestCircuitBreakerStateTransitions 覆盖 State() 的 closed/open/half-open 三种描述分支。
func TestCircuitBreakerStateTransitions(t *testing.T) {
	cb := NewCircuitBreaker(2, 10*time.Millisecond, 100*time.Millisecond)

	if got := cb.State(); got != "closed" {
		t.Fatalf("初始状态应为 closed，实际 %q", got)
	}

	// 两次失败后断路器打开
	cb.RecordFailure()
	cb.RecordFailure()
	if got := cb.State(); got == "closed" || got == "half-open" {
		t.Fatalf("失败后状态应为 open，实际 %q", got)
	}
	if cb.Allow() {
		t.Fatal("冷却期内不应放行")
	}

	// 冷却结束后首次 Allow 进入 half-open
	time.Sleep(15 * time.Millisecond)
	if !cb.Allow() {
		t.Fatal("冷却结束后应进入 half-open 并放行")
	}
	if got := cb.State(); got != "half-open" {
		t.Fatalf("状态应为 half-open，实际 %q", got)
	}
}

// TestCircuitBreakerCooldownCap 覆盖 trip() 中 currentCooldown 翻倍后超过 maxCooldown 被封顶的分支。
func TestCircuitBreakerCooldownCap(t *testing.T) {
	// 50ms * 2 = 100ms > 80ms，应被封顶为 80ms
	cb := NewCircuitBreaker(1, 50*time.Millisecond, 80*time.Millisecond)
	cb.RecordFailure()
	if got := cb.CurrentCooldown(); got != 80*time.Millisecond {
		t.Fatalf("冷却时间应被封顶为 80ms，实际 %v", got)
	}
}
