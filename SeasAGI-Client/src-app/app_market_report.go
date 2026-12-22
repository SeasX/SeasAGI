package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
)

// TM-6 (2026-12-17): every 30 seconds the client reports the
// accumulated Token Market activity to the enterprise platform (only
// when non-empty:
// buyer consumption through grants and seller sales through the local
// node). The platform ledger stays the metering authority; these
// reports exist so both sides and the platform can reconcile.

// SetClientTimezone lets the frontend hand over the exact IANA
// timezone (Intl API), which Go cannot reliably derive on its own.
func (a *App) SetClientTimezone(tz string) {
	a.tunnelMu.Lock()
	a.clientTimezone = strings.TrimSpace(tz)
	a.tunnelMu.Unlock()
}

func (a *App) localTimezone() string {
	a.tunnelMu.Lock()
	tz := a.clientTimezone
	a.tunnelMu.Unlock()
	if tz != "" {
		return tz
	}
	if v := strings.TrimSpace(os.Getenv("TZ")); v != "" {
		return strings.TrimPrefix(v, ":")
	}
	// macOS/Linux: /etc/localtime symlinks into the zoneinfo tree.
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if idx := strings.Index(target, "zoneinfo/"); idx >= 0 {
			return target[idx+len("zoneinfo/"):]
		}
		if abs, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			if idx := strings.Index(abs, "zoneinfo/"); idx >= 0 {
				return abs[idx+len("zoneinfo/"):]
			}
		}
	}
	return ""
}

func (a *App) ensureDeviceID() string {
	if id := a.configSvc.GetDeviceID(); id != "" {
		return id
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	id := "dev_" + hex.EncodeToString(buf)
	_ = a.configSvc.SetDeviceID(id)
	return id
}

// marketReportID derives the idempotency key for one activity report.
// It must depend ONLY on fields that are identical across a retry of
// the same window — device, window start, role, grant, model. An
// earlier version also hashed the window end and the counts: when a
// report reached the server but its response was lost, the retry
// produced a fresh ID and the server double-counted the window
// (TM-12). Counts are excluded for the same reason: restored entries
// may merge with newer activity before the retry goes out.
func marketReportID(deviceID string, windowStart time.Time, e gateway.MarketActivityEntry) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s",
		deviceID, windowStart.Format(time.RFC3339), e.Role, e.GrantID, e.Model)))
	return hex.EncodeToString(sum[:16])
}

// StartMarketReporter runs the 30s reporting loop for the app's
// lifetime. Safe to call more than once.
func (a *App) startMarketReporter(ctx context.Context) {
	if !atomic.CompareAndSwapInt32(&a.reporterRunning, 0, 1) {
		return
	}
	a.reportWindowStart = time.Now().UTC()
	go func() {
		defer atomic.StoreInt32(&a.reporterRunning, 0)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.marketReportTick()
			}
		}
	}()
}

func (a *App) marketReportTick() {
	if !a.authSvc.IsLoggedIn() {
		return
	}
	deviceID := a.ensureDeviceID()
	if deviceID == "" {
		return
	}
	now := time.Now().UTC()

	// Presence moved out (MSG-4, 2026-12-18): the heartbeat is a
	// standalone 10-minute loop in app_heartbeat.go, which also
	// receives server→client messages. This 30s loop now only
	// carries market activity and combo metrics.

	// Combo metrics: flush the accumulated window when non-empty
	// (2026-12-18). Runs before the activity early-return below so a
	// combo-only window is not held back by an empty market window.
	a.flushComboMetrics()

	// Activity: only when something accumulated (TM-6).
	entries := gateway.DrainMarketActivity()
	if len(entries) == 0 {
		a.reportWindowStart = now
		return
	}
	windowStart := a.reportWindowStart
	reports := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		reports = append(reports, map[string]any{
			"client_report_id": marketReportID(deviceID, windowStart, e),
			"role":             e.Role,
			"device_id":        deviceID,
			"grant_id":         e.GrantID,
			"model":            e.Model,
			"requests":         e.Requests,
			"input_tokens":     e.InputTokens,
			"output_tokens":    e.OutputTokens,
			"error_count":      e.Errors,
			"window_start":     windowStart.Format(time.RFC3339),
			"window_end":       now.Format(time.RFC3339),
		})
	}
	payload, _ := json.Marshal(map[string]any{"reports": reports})
	status, _, err := a.authSvc.DoPlatformRequest(http.MethodPost, "/token-market/activity-reports", payload)
	if err != nil || status >= 400 {
		// Keep the counts for the next tick instead of losing them.
		gateway.RestoreMarketActivity(entries)
		return
	}
	a.reportWindowStart = now
}

// --- TM-4 tunnel lifecycle -------------------------------------------------

func (a *App) startNodeTunnel() {
	cfg := a.configSvc.GetMarketNodeConfig()
	if !cfg.Enabled || cfg.Transport != "tunnel" || cfg.NodeID == "" {
		return
	}
	relay := a.marketRelayURL()
	if relay == "" {
		return
	}
	a.tunnelMu.Lock()
	if a.tunnelCancel != nil {
		a.tunnelMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.tunnelCancel = cancel
	a.tunnelMu.Unlock()
	go gateway.RunNodeTunnel(ctx, relay, cfg.NodeID, a.gatewaySvc)
}

func (a *App) stopNodeTunnel() {
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.tunnelCancel != nil {
		a.tunnelCancel()
		a.tunnelCancel = nil
	}
}
