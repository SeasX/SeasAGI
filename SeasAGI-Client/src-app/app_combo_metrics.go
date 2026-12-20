package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
)

// comboMetricDeliveryAttempts bounds retries for undeliverable combo
// metrics (ON-10, 2026-12-18): a combo the server permanently rejects
// (403/404) is dropped at once; transient failures are restored, but
// after this many failed windows the accumulated entry is dropped with
// a log line instead of retrying every 30s forever.
var comboMetricDeliveryAttempts = struct {
	sync.Mutex
	counts map[string]int
}{counts: map[string]int{}}

const maxComboMetricDeliveryAttempts = 20

func comboMetricAttempt(name string) int {
	comboMetricDeliveryAttempts.Lock()
	defer comboMetricDeliveryAttempts.Unlock()
	comboMetricDeliveryAttempts.counts[name]++
	return comboMetricDeliveryAttempts.counts[name]
}

func comboMetricDelivered(name string) {
	comboMetricDeliveryAttempts.Lock()
	defer comboMetricDeliveryAttempts.Unlock()
	delete(comboMetricDeliveryAttempts.counts, name)
}

// Combo metrics upload (2026-12-18, Neeke approved): the gateway already
// aggregates per-combo routing metrics in-process (requests, fallbacks,
// step-1 / last-step hit rates, errors, latency). Every market-report
// tick, the accumulated window is flushed to the platform's
// user-authenticated POST /combo-metrics/report, which writes
// model_combo_metrics — the rows the admin summary reads. Before this,
// that table had no producer at all.
//
// Only combos that exist in the user's cloud account can be reported:
// the metrics row references the cloud combo_id. Local-only combos are
// restored to the accumulator and retried on later ticks, so their
// windows flush once the combo is pushed to the cloud. Any failed POST
// restores the whole batch (metrics are statistical; a rare double
// count after a lost response is acceptable).
func (a *App) flushComboMetrics() {
	if a.gatewaySvc == nil || !a.authSvc.IsLoggedIn() {
		return
	}
	entries := a.gatewaySvc.DrainComboRouteMetrics()
	if len(entries) == 0 {
		return
	}

	cloud, err := a.authSvc.FetchCloudCombos()
	if err != nil {
		a.gatewaySvc.RestoreComboRouteMetrics(entries)
		return
	}
	byLogical := make(map[string]struct {
		id      string
		version int
	}, len(cloud))
	for _, c := range cloud {
		if c.ComboID != "" && c.LogicalName != "" {
			byLogical[c.LogicalName] = struct {
				id      string
				version int
			}{c.ComboID, c.Version}
		}
	}
	// Local combo name → logical name (the metrics accumulator keys by
	// the requested model name, which is the combo's name or logical
	// name).
	logicalOf := make(map[string]string)
	for _, combo := range a.configSvc.ListModelCombos() {
		logical := combo.LogicalName
		if logical == "" {
			logical = combo.Name
		}
		logicalOf[combo.Name] = logical
		logicalOf[logical] = logical
	}

	var undelivered []gateway.ComboRouteMetrics
	for _, e := range entries {
		logical := logicalOf[e.ComboName]
		if logical == "" {
			logical = e.ComboName
		}
		target, ok := byLogical[logical]
		if !ok {
			// Not in the cloud account (yet): restored for a later tick,
			// but bounded — a combo that never gets pushed must not pin
			// its window in the accumulator forever (ON-10).
			if comboMetricAttempt(e.ComboName) > maxComboMetricDeliveryAttempts {
				log.Printf("combo metrics: %s still not in cloud after %d ticks; dropping window", e.ComboName, maxComboMetricDeliveryAttempts)
				comboMetricDelivered(e.ComboName)
				continue
			}
			undelivered = append(undelivered, e)
			continue
		}
		body, _ := json.Marshal(map[string]any{
			"combo_id":           target.id,
			"version":            target.version,
			"request_count":      e.TotalRequests,
			"fallback_count":     e.TotalFallbacks,
			"step1_hit_rate":     e.Step1HitRate,
			"last_step_hit_rate": e.LastStepHitRate,
			"avg_latency_ms":     e.AvgLatencyMs,
			"error_rate":         e.ErrorRate,
		})
		status, _, err := a.authSvc.DoPlatformRequest(http.MethodPost, "/combo-metrics/report", body)
		if err == nil && status < 300 {
			comboMetricDelivered(e.ComboName)
			continue
		}
		// ON-10: permanent rejections (not owner / combo deleted) will
		// never succeed — drop the window instead of retrying forever.
		if status == http.StatusForbidden || status == http.StatusNotFound {
			log.Printf("combo metrics: server permanently rejected %s (HTTP %d); dropping window", e.ComboName, status)
			comboMetricDelivered(e.ComboName)
			continue
		}
		if comboMetricAttempt(e.ComboName) > maxComboMetricDeliveryAttempts {
			log.Printf("combo metrics: %s undeliverable after %d attempts; dropping window", e.ComboName, maxComboMetricDeliveryAttempts)
			comboMetricDelivered(e.ComboName)
			continue
		}
		undelivered = append(undelivered, e)
	}
	if len(undelivered) > 0 {
		a.gatewaySvc.RestoreComboRouteMetrics(undelivered)
	}
}
