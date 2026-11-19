package database

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/timeutil"
)

const (
	defaultTraceRetentionDays   = 30
	defaultTracePurgeIntervalHr = 6
)

// TraceRetentionConfig describes the retention policy for trace_records.
type TraceRetentionConfig struct {
	Enabled   bool
	Retention time.Duration
	Interval  time.Duration
}

// TraceRetentionConfigFromEnv reads the same environment-variable semantics as relay-gateway:
//   - TRACE_RETENTION_DAYS: retention days, default 30; <=0 disables purging
//   - TRACE_PURGE_INTERVAL_HOURS: purge interval in hours, default 6; <1 is treated as 1
//
// Invalid values fall back to the defaults.
func TraceRetentionConfigFromEnv() TraceRetentionConfig {
	days := defaultTraceRetentionDays
	if v := strings.TrimSpace(os.Getenv("TRACE_RETENTION_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			days = n
		}
	}

	hours := defaultTracePurgeIntervalHr
	if v := strings.TrimSpace(os.Getenv("TRACE_PURGE_INTERVAL_HOURS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			hours = n
		}
	}
	if hours < 1 {
		hours = 1
	}

	if days <= 0 {
		return TraceRetentionConfig{Enabled: false}
	}
	return TraceRetentionConfig{
		Enabled:   true,
		Retention: time.Duration(days) * 24 * time.Hour,
		Interval:  time.Duration(hours) * time.Hour,
	}
}

// PurgeTraceRecordsBefore deletes trace records whose created_at is earlier than before.
// It compares with datetime() to tolerate legacy data that mixes RFC3339 and SQLite space-separated formats.
func PurgeTraceRecordsBefore(before time.Time) (int64, error) {
	if DB == nil {
		return 0, nil
	}
	result, err := DB.Exec(`DELETE FROM trace_records WHERE datetime(created_at) < datetime(?)`, timeutil.FormatSQLite(before))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// StartTraceRetention purges once immediately when enabled, then on each Interval; it exits when ctx is done.
func StartTraceRetention(ctx context.Context, cfg TraceRetentionConfig) {
	if !cfg.Enabled || cfg.Retention <= 0 {
		logging.Infof("trace retention disabled")
		return
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Duration(defaultTracePurgeIntervalHr) * time.Hour
	}

	purge := func() {
		cutoff := time.Now().Add(-cfg.Retention)
		n, err := PurgeTraceRecordsBefore(cutoff)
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
