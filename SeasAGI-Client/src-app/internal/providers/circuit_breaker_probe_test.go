package providers

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openBreaker(t *testing.T, reset time.Duration) *CircuitBreaker {
	t.Helper()
	cb := NewCircuitBreaker(1, reset)
	cb.RecordFailure()
	if allowed, _ := cb.TryAcquire(); allowed {
		t.Fatal("breaker must reject inside the reset window")
	}
	return cb
}

func TestTryAcquireClosedAdmitsWithoutProbe(t *testing.T) {
	cb := NewCircuitBreaker(3, time.Minute)
	for i := 0; i < 5; i++ {
		allowed, probe := cb.TryAcquire()
		if !allowed || probe {
			t.Fatalf("closed breaker: (%v, %v), want (true, false)", allowed, probe)
		}
	}
}

// Once the reset window elapses, exactly one concurrent caller becomes the recovery probe.
func TestTryAcquireAdmitsSingleHalfOpenProbe(t *testing.T) {
	cb := openBreaker(t, 30*time.Millisecond)
	time.Sleep(50 * time.Millisecond)

	var admitted, probes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if allowed, probe := cb.TryAcquire(); allowed {
				admitted.Add(1)
				if probe {
					probes.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if admitted.Load() != 1 || probes.Load() != 1 {
		t.Fatalf("half-open admitted=%d probes=%d, want exactly one probe", admitted.Load(), probes.Load())
	}
	if cb.State() != "half-open" {
		t.Fatalf("state = %s, want half-open while probing", cb.State())
	}
}

func TestProbeSuccessClosesBreaker(t *testing.T) {
	cb := openBreaker(t, 20*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	if _, probe := cb.TryAcquire(); !probe {
		t.Fatal("expected the probe slot")
	}
	cb.RecordSuccess()
	for i := 0; i < 3; i++ {
		if allowed, probe := cb.TryAcquire(); !allowed || probe {
			t.Fatalf("after probe success: (%v, %v), want closed admission", allowed, probe)
		}
	}
	if cb.State() != "closed" {
		t.Fatalf("state = %s, want closed", cb.State())
	}
}

func TestProbeFailureReopensForFullWindow(t *testing.T) {
	cb := openBreaker(t, 40*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	if _, probe := cb.TryAcquire(); !probe {
		t.Fatal("expected the probe slot")
	}
	cb.RecordProbeFailure()
	if allowed, _ := cb.TryAcquire(); allowed {
		t.Fatal("a failed probe must re-open the breaker")
	}
	at, ok := cb.NextAttemptAt()
	if !ok || time.Until(at) <= 0 {
		t.Fatalf("NextAttemptAt = (%v, %v), want a future reopen time", at, ok)
	}
	time.Sleep(60 * time.Millisecond)
	if _, probe := cb.TryAcquire(); !probe {
		t.Fatal("after the new window a fresh probe must be admitted")
	}
}

func TestReleaseProbeLetsNextCallerProbe(t *testing.T) {
	cb := openBreaker(t, 20*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	if _, probe := cb.TryAcquire(); !probe {
		t.Fatal("expected the probe slot")
	}
	if allowed, _ := cb.TryAcquire(); allowed {
		t.Fatal("second caller must wait while the probe is in flight")
	}
	cb.ReleaseProbe()
	if allowed, probe := cb.TryAcquire(); !allowed || !probe {
		t.Fatalf("after release: (%v, %v), want a new probe", allowed, probe)
	}
}

func TestStaleProbeLeaseExpires(t *testing.T) {
	cb := openBreaker(t, 10*time.Millisecond)
	cb.probeLease = 30 * time.Millisecond
	time.Sleep(20 * time.Millisecond)
	if _, probe := cb.TryAcquire(); !probe {
		t.Fatal("expected the probe slot")
	}
	time.Sleep(40 * time.Millisecond)
	if allowed, probe := cb.TryAcquire(); !allowed || !probe {
		t.Fatalf("leaked probe must expire: (%v, %v)", allowed, probe)
	}
}

func TestNextAttemptAtClosed(t *testing.T) {
	cb := NewCircuitBreaker(2, time.Minute)
	if _, ok := cb.NextAttemptAt(); ok {
		t.Fatal("closed breaker has no pending reopen time")
	}
}
