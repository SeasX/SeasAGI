package gateway

// ComboRouteMetrics tracks route-level metrics per combo
type ComboRouteMetrics struct {
	ComboName        string  `json:"combo_name"`
	TotalRequests    int     `json:"total_requests"`
	TotalFallbacks   int     `json:"total_fallbacks"`
	Step1Success     int     `json:"step1_success"`
	LastStepFallback int     `json:"last_step_fallback"`
	Step1HitRate     float64 `json:"step1_hit_rate"`
	LastStepHitRate  float64 `json:"last_step_hit_rate"`
	AvgAttempts      float64 `json:"avg_attempts"`
	TaskType         string  `json:"task_type"`
	// Errors and latency feed the cloud combo-metrics upload (2026-12-18):
	// the platform's model_combo_metrics rows carry an error rate and an
	// average latency, which the original counters could not express.
	Errors         int     `json:"errors"`
	TotalLatencyMs int64   `json:"total_latency_ms"`
	AvgLatencyMs   float64 `json:"avg_latency_ms"`
	ErrorRate      float64 `json:"error_rate"`
}

// recordComboMetrics records routing metrics for a combo request.
// latencyMs is the wall time of the routing execution (time to the
// upstream response for the forward path; full synthesis time for
// fusion).
func (s *Service) recordComboMetrics(comboName string, numAttempts int, success bool, latencyMs int64) {
	if comboName == "" {
		return
	}
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()

	metrics, ok := s.comboMetrics[comboName]
	if !ok {
		metrics = &ComboRouteMetrics{
			ComboName: comboName,
		}
		s.comboMetrics[comboName] = metrics
	}

	metrics.TotalRequests++
	if numAttempts > 1 {
		metrics.TotalFallbacks++
	}
	if !success {
		metrics.Errors++
	}
	if numAttempts == 1 && success {
		metrics.Step1Success++
	} else if success && numAttempts >= 2 {
		metrics.LastStepFallback++
	}
	if latencyMs > 0 {
		metrics.TotalLatencyMs += latencyMs
	}

	// Update derived rates
	if metrics.TotalRequests > 0 {
		metrics.Step1HitRate = float64(metrics.Step1Success) / float64(metrics.TotalRequests)
		metrics.LastStepHitRate = float64(metrics.LastStepFallback) / float64(metrics.TotalRequests)
		metrics.ErrorRate = float64(metrics.Errors) / float64(metrics.TotalRequests)
		metrics.AvgLatencyMs = float64(metrics.TotalLatencyMs) / float64(metrics.TotalRequests)
	}
	metrics.AvgAttempts = (metrics.AvgAttempts*float64(metrics.TotalRequests-1) + float64(numAttempts)) / float64(metrics.TotalRequests)
}

// DrainComboRouteMetrics returns the accumulated per-combo metrics and
// resets the counters, for the periodic cloud upload. Pair with
// RestoreComboRouteMetrics when an upload fails so a window is not
// lost.
func (s *Service) DrainComboRouteMetrics() []ComboRouteMetrics {
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	result := make([]ComboRouteMetrics, 0, len(s.comboMetrics))
	for _, m := range s.comboMetrics {
		result = append(result, *m)
	}
	s.comboMetrics = make(map[string]*ComboRouteMetrics)
	return result
}

// RestoreComboRouteMetrics merges previously drained metrics back into
// the accumulator (upload retry path).
func (s *Service) RestoreComboRouteMetrics(entries []ComboRouteMetrics) {
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	for _, e := range entries {
		m, ok := s.comboMetrics[e.ComboName]
		if !ok {
			m = &ComboRouteMetrics{ComboName: e.ComboName}
			s.comboMetrics[e.ComboName] = m
		}
		// ON-10 (2026-12-18): AvgAttempts is a running mean — merge it
		// weighted by request counts instead of dropping it (the old
		// merge reset it, so any failed upload permanently skewed the
		// local average low).
		prevTotal := m.TotalRequests
		m.TotalRequests += e.TotalRequests
		m.TotalFallbacks += e.TotalFallbacks
		m.Step1Success += e.Step1Success
		m.LastStepFallback += e.LastStepFallback
		m.Errors += e.Errors
		m.TotalLatencyMs += e.TotalLatencyMs
		if m.TotalRequests > 0 {
			m.AvgAttempts = (m.AvgAttempts*float64(prevTotal) + e.AvgAttempts*float64(e.TotalRequests)) / float64(m.TotalRequests)
			m.Step1HitRate = float64(m.Step1Success) / float64(m.TotalRequests)
			m.LastStepHitRate = float64(m.LastStepFallback) / float64(m.TotalRequests)
			m.ErrorRate = float64(m.Errors) / float64(m.TotalRequests)
			m.AvgLatencyMs = float64(m.TotalLatencyMs) / float64(m.TotalRequests)
		}
	}
}

// GetComboRouteMetrics returns aggregated route metrics for all tracked combos
func (s *Service) GetComboRouteMetrics() []ComboRouteMetrics {
	s.metricsMu.RLock()
	defer s.metricsMu.RUnlock()

	result := make([]ComboRouteMetrics, 0, len(s.comboMetrics))
	for _, m := range s.comboMetrics {
		result = append(result, *m)
	}
	return result
}

// ResetComboRouteMetrics resets all combo route metrics
func (s *Service) ResetComboRouteMetrics() {
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	s.comboMetrics = make(map[string]*ComboRouteMetrics)
}

// SyncChannelConcurrencyLimits updates the concurrency limiter with the latest
// channel MaxConcurrent settings. Call this after channel configuration changes.
func (s *Service) SyncChannelConcurrencyLimits() {
	channels, _ := s.configSvc.ListChannels()
	for _, ch := range channels {
		s.concurrencyLimiter.SetLimit(ch.ChannelID, ch.MaxConcurrent)
	}
}

// GetConcurrencyInflight returns the current in-flight count for a channel.
func (s *Service) GetConcurrencyInflight(channelID string) int {
	return s.concurrencyLimiter.Inflight(channelID)
}
