package trace

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
)

const (
	defaultRetentionDays   = 30
	defaultPurgeIntervalHr = 6
)

// RetentionConfig describes the trace retention policy.
// The cleanup loop is not started when Enabled is false; Retention <= 0 is also treated as disabled.
type RetentionConfig struct {
	Enabled   bool
	Retention time.Duration
	Interval  time.Duration
}

// RetentionConfigFromEnv reads the trace retention config:
//   - TRACE_RETENTION_DAYS: retention days, default 30; <=0 disables cleanup
//   - TRACE_PURGE_INTERVAL_HOURS: purge interval in hours, default 6; <1 is treated as 1
//
// Invalid values fall back to defaults to avoid misconfiguration accidentally disabling cleanup or making it too frequent.
func RetentionConfigFromEnv() RetentionConfig {
	days := defaultRetentionDays
	if v := strings.TrimSpace(os.Getenv("TRACE_RETENTION_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			days = n
		}
	}

	hours := defaultPurgeIntervalHr
	if v := strings.TrimSpace(os.Getenv("TRACE_PURGE_INTERVAL_HOURS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			hours = n
		}
	}
	if hours < 1 {
		hours = 1
	}

	if days <= 0 {
		return RetentionConfig{Enabled: false}
	}
	return RetentionConfig{
		Enabled:   true,
		Retention: time.Duration(days) * 24 * time.Hour,
		Interval:  time.Duration(hours) * time.Hour,
	}
}

// StartRetention, when enabled, runs one purge immediately on the current goroutine, then purges periodically by Interval;
// the loop exits when ctx is done.
func StartRetention(ctx context.Context, store *TraceStore, cfg RetentionConfig) {
	if !cfg.Enabled || cfg.Retention <= 0 {
		logging.Infof("trace retention disabled")
		return
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Duration(defaultPurgeIntervalHr) * time.Hour
	}

	purge := func() {
		cutoff := time.Now().Add(-cfg.Retention)
		n, err := store.PurgeBefore(cutoff)
		if err != nil {
			logging.Errorf("trace retention purge failed (before %s): %v", cutoff.Format(time.RFC3339), err)
			return
		}
		logging.Infof("trace retention purged %d records older than %s", n, cutoff.Format(time.RFC3339))
	}

	logging.Infof("trace retention enabled: keep %s, purge every %s", cfg.Retention, cfg.Interval)
	purge()

	go func() {
		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				logging.Infof("trace retention stopped")
				return
			case <-ticker.C:
				purge()
			}
		}
	}()
}
