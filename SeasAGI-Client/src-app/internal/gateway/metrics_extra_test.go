package gateway

// metrics.go supplemental tests: covers combo routing metric aggregation/read/reset, channel concurrency cap sync, and in-flight reads.

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

func TestRecordComboMetricsAggregation(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}

	// An empty combo name must be ignored
	s.recordComboMetrics("", 1, true, 0)
	if len(s.comboMetrics) != 0 {
		t.Fatalf("empty combo name must be ignored, got %+v", s.comboMetrics)
	}

	s.recordComboMetrics("combo-a", 1, true, 120)  // hit on first step
	s.recordComboMetrics("combo-a", 3, true, 300)  // hit on last step
	s.recordComboMetrics("combo-a", 2, false, 200) // failure

	s.metricsMu.RLock()
	m := s.comboMetrics["combo-a"]
	s.metricsMu.RUnlock()
	if m == nil {
		t.Fatal("expected metrics for combo-a")
	}
	if m.ComboName != "combo-a" || m.TotalRequests != 3 || m.TotalFallbacks != 2 {
		t.Fatalf("unexpected counters: %+v", m)
	}
	if m.Step1Success != 1 || m.LastStepFallback != 1 {
		t.Fatalf("unexpected hit counters: %+v", m)
	}
	if m.Step1HitRate != float64(1)/3 || m.LastStepHitRate != float64(1)/3 {
		t.Fatalf("unexpected hit rates: %+v", m)
	}
	if m.AvgAttempts != 2 {
		t.Fatalf("avg attempts = %v, want 2", m.AvgAttempts)
	}
}

func TestGetComboRouteMetricsReturnsCopies(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}
	s.recordComboMetrics("combo-b", 1, true, 0)

	got := s.GetComboRouteMetrics()
	if len(got) != 1 || got[0].ComboName != "combo-b" {
		t.Fatalf("unexpected metrics: %+v", got)
	}
	// The return value is a copy; modifying it must not affect internal state
	got[0].TotalRequests = 99
	if again := s.GetComboRouteMetrics(); again[0].TotalRequests != 1 {
		t.Fatalf("GetComboRouteMetrics must return copies, got %+v", again)
	}
}

func TestResetComboRouteMetrics(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}
	s.recordComboMetrics("combo-c", 1, true, 0)

	s.ResetComboRouteMetrics()
	if got := s.GetComboRouteMetrics(); len(got) != 0 {
		t.Fatalf("metrics should be reset, got %+v", got)
	}
}

func TestSyncChannelConcurrencyLimits(t *testing.T) {
	svc, _ := newServiceFromState(t, map[string]any{
		"config": map[string]any{},
		"channels": []map[string]any{
			{"channel_id": "ch-sync-1", "channel_type": "byok", "provider_type": "openai", "enabled": true, "weight": 1, "max_concurrent": 4},
			{"channel_id": "ch-sync-2", "channel_type": "byok", "provider_type": "openai", "enabled": true, "weight": 1, "max_concurrent": 0},
		},
	})
	svc.concurrencyLimiter = providers.NewConcurrencyLimiter()

	svc.SyncChannelConcurrencyLimits()

	if got := svc.concurrencyLimiter.GetLimit("ch-sync-1"); got != 4 {
		t.Fatalf("ch-sync-1 limit = %d, want 4", got)
	}
	if got := svc.concurrencyLimiter.GetLimit("ch-sync-2"); got != 0 {
		t.Fatalf("ch-sync-2 limit = %d, want 0 (unlimited)", got)
	}
}

func TestGetConcurrencyInflight(t *testing.T) {
	lim := providers.NewConcurrencyLimiter()
	lim.SetLimit("ch-inflight", 2)
	s := &Service{concurrencyLimiter: lim}

	if got := s.GetConcurrencyInflight("ch-inflight"); got != 0 {
		t.Fatalf("initial inflight = %d, want 0", got)
	}
	if !lim.Acquire("ch-inflight") {
		t.Fatal("acquire should succeed")
	}
	if got := s.GetConcurrencyInflight("ch-inflight"); got != 1 {
		t.Fatalf("inflight = %d, want 1", got)
	}
	lim.Release("ch-inflight")
	if got := s.GetConcurrencyInflight("ch-inflight"); got != 0 {
		t.Fatalf("inflight after release = %d, want 0", got)
	}
}

func TestComboMetricsDrainAndRestore(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}
	s.recordComboMetrics("combo-drain", 1, true, 100)
	s.recordComboMetrics("combo-drain", 2, false, 300)

	drained := s.DrainComboRouteMetrics()
	if len(drained) != 1 {
		t.Fatalf("drained %d entries, want 1", len(drained))
	}
	d := drained[0]
	if d.TotalRequests != 2 || d.Errors != 1 || d.ErrorRate != 0.5 {
		t.Fatalf("drained counters wrong: %+v", d)
	}
	if d.AvgLatencyMs != 200 {
		t.Fatalf("avg latency = %v, want 200", d.AvgLatencyMs)
	}
	if got := s.GetComboRouteMetrics(); len(got) != 0 {
		t.Fatalf("accumulator not empty after drain: %v", got)
	}

	// A failed upload restores the window; new activity merges on top.
	s.RestoreComboRouteMetrics(drained)
	s.recordComboMetrics("combo-drain", 1, true, 100)
	got := s.GetComboRouteMetrics()
	if len(got) != 1 || got[0].TotalRequests != 3 || got[0].TotalLatencyMs != 500 {
		t.Fatalf("restored+merged metrics wrong: %+v", got)
	}
}
