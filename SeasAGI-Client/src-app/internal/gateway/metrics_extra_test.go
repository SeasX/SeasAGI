package gateway

// metrics.go 补测：覆盖组合路由指标聚合/读取/重置、通道并发上限同步与 in-flight 读取。

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

func TestRecordComboMetricsAggregation(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}

	// 空组合名必须被忽略
	s.recordComboMetrics("", 1, true)
	if len(s.comboMetrics) != 0 {
		t.Fatalf("empty combo name must be ignored, got %+v", s.comboMetrics)
	}

	s.recordComboMetrics("combo-a", 1, true)  // 首步命中
	s.recordComboMetrics("combo-a", 3, true)  // 末步命中
	s.recordComboMetrics("combo-a", 2, false) // 失败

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
	s.recordComboMetrics("combo-b", 1, true)

	got := s.GetComboRouteMetrics()
	if len(got) != 1 || got[0].ComboName != "combo-b" {
		t.Fatalf("unexpected metrics: %+v", got)
	}
	// 返回值是副本，修改不应影响内部状态
	got[0].TotalRequests = 99
	if again := s.GetComboRouteMetrics(); again[0].TotalRequests != 1 {
		t.Fatalf("GetComboRouteMetrics must return copies, got %+v", again)
	}
}

func TestResetComboRouteMetrics(t *testing.T) {
	s := &Service{comboMetrics: make(map[string]*ComboRouteMetrics)}
	s.recordComboMetrics("combo-c", 1, true)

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
