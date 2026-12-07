package main

import (
	"fmt"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// === UI-Batch 7: Settings page enhancements ===

// GetLogRotationConfig returns the log rotation config.
func (a *App) GetLogRotationConfig() map[string]any {
	if a.logRotator == nil {
		return map[string]any{
			"max_file_size_mb": 0,
			"retention_days":   0,
			"max_files":        0,
			"current_size_mb":  0,
		}
	}
	cfg := a.logRotator.Config()
	size, _ := a.logRotator.TotalSize()
	return map[string]any{
		"max_file_size_mb": cfg.MaxFileSize / (1024 * 1024),
		"retention_days":   cfg.RetentionDays,
		"max_files":        cfg.MaxFiles,
		"current_size_mb":  size / (1024 * 1024),
	}
}

// SetLogRotationConfig sets the log rotation config (units match GetLogRotationConfig).
func (a *App) SetLogRotationConfig(cfg map[string]any) error {
	if a.logRotator == nil {
		return fmt.Errorf("log rotator not initialized")
	}
	cur := a.logRotator.Config()
	next := cur
	if v, ok := numberToInt(cfg["max_file_size_mb"]); ok && v > 0 {
		next.MaxFileSize = int64(v) * 1024 * 1024
	}
	if v, ok := numberToInt(cfg["retention_days"]); ok && v > 0 {
		next.RetentionDays = v
	}
	if v, ok := numberToInt(cfg["max_files"]); ok && v > 0 {
		next.MaxFiles = v
	}
	a.logRotator.UpdateConfig(next)
	return nil
}

// SetLogRotator injects the log rotator.
func (a *App) SetLogRotator(r *logging.LogRotator) {
	a.logRotator = r
}

func (a *App) GetDailyUsage(days int) []usage.DailyUsage {
	return a.usageSvc.GetDailyUsage(days)
}

func (a *App) GetTotalUsage() map[string]interface{} {
	return a.usageSvc.GetTotalUsage()
}

// GetAgentUsage returns usage aggregated by Agent/Session (ENH-9 T4).
func (a *App) GetAgentUsage() []usage.AgentUsage {
	return a.usageSvc.GetAgentUsage()
}

func (a *App) RecordUsage(channelID, channelName, model string, inputTokens, outputTokens int64) {
	a.usageSvc.RecordUsage(channelID, channelName, model, inputTokens, outputTokens)
}

func (a *App) ListModelPricing() []usage.ModelPricing {
	return a.usageSvc.ListPricing()
}

func (a *App) SaveModelPricing(pricing []usage.ModelPricing) error {
	return a.usageSvc.SavePricing(pricing)
}

// GetUnknownModelPolicy returns the billing policy for unknown models: fallback (fallback price) or reject (refuse to bill).
func (a *App) GetUnknownModelPolicy() string {
	return string(a.usageSvc.UnknownModelPolicy())
}

// SetUnknownModelPolicy sets the unknown model billing policy; an invalid value returns an error and leaves the current policy unchanged.
func (a *App) SetUnknownModelPolicy(policy string) error {
	return a.usageSvc.SetUnknownModelPolicy(usage.UnknownModelPolicy(policy))
}

func (a *App) GetUsageSummary() map[string]any {
	summary := a.usageSvc.GetUsageSummary()
	return map[string]any{
		"month_requests":      summary.MonthRequests,
		"month_input_tokens":  summary.MonthInputTokens,
		"month_output_tokens": summary.MonthOutputTokens,
		"month_cost_micro":    summary.MonthCostMicro,
		"month_cost_usd":      summary.MonthCostUSD,
	}
}

// GetRecentUsageRecords returns the most recent N usage records (with price evidence), newest first.
func (a *App) GetRecentUsageRecords(limit int) []usage.UsageRecord {
	records := a.usageSvc.GetAllRecords()
	if limit <= 0 || limit > len(records) {
		limit = len(records)
	}
	if limit > 200 {
		limit = 200
	}
	out := make([]usage.UsageRecord, 0, limit)
	for i := len(records) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, records[i])
	}
	return out
}

// GetShadowPricing returns the shadow price list; shadow prices are for comparison only and do not affect billing.
func (a *App) GetShadowPricing() []usage.ModelPricing {
	return a.usageSvc.GetShadowPricing()
}

// SetShadowPricing saves the shadow price list; an empty list disables shadow-price comparison.
func (a *App) SetShadowPricing(pricing []usage.ModelPricing) error {
	a.usageSvc.SetShadowPricing(pricing)
	return nil
}

// GetProjectUsage returns local usage aggregated by project/cost center for the current calendar month.
func (a *App) GetProjectUsage() []usage.ProjectUsage {
	return a.usageSvc.GetProjectUsage()
}

// GetAttribution returns the local default project/cost-center attribution.
func (a *App) GetAttribution() config.AttributionConfig {
	return a.configSvc.GetAttribution()
}

// SetAttribution saves the local default attribution; request headers can still override it.
func (a *App) SetAttribution(cfg config.AttributionConfig) error {
	return a.configSvc.SetAttribution(cfg)
}

// GetRateLimitConfig returns the rate limit config.
func (a *App) GetRateLimitConfig() map[string]any {
	cfg := a.configSvc.GetRateLimitConfig()
	return map[string]any{
		"enabled":                cfg.Enabled,
		"default_rpm":            cfg.DefaultRPM,
		"default_tpm":            cfg.DefaultTPM,
		"min_interval_ms":        cfg.MinIntervalMs,
		"max_concurrent":         cfg.MaxConcurrent,
		"max_wait_ms":            cfg.MaxWaitMs,
		"monthly_cost_limit_usd": cfg.MonthlyCostLimitUSD,
		"channel_overrides":      cfg.ChannelOverrides,
	}
}

// SetRateLimitConfig sets the rate limit config.
func (a *App) SetRateLimitConfig(cfg map[string]any) error {
	parsed := config.RateLimitConfig{}
	if v, ok := cfg["enabled"]; ok {
		parsed.Enabled, _ = v.(bool)
	}
	if v, ok := cfg["default_rpm"]; ok {
		parsed.DefaultRPM, _ = toInt(v)
	}
	if v, ok := cfg["default_tpm"]; ok {
		parsed.DefaultTPM, _ = toInt(v)
	}
	if v, ok := cfg["min_interval_ms"]; ok {
		parsed.MinIntervalMs, _ = toInt(v)
	}
	if v, ok := cfg["max_concurrent"]; ok {
		parsed.MaxConcurrent, _ = toInt(v)
	}
	if v, ok := cfg["max_wait_ms"]; ok {
		parsed.MaxWaitMs, _ = toInt(v)
	}
	if v, ok := cfg["monthly_cost_limit_usd"]; ok {
		parsed.MonthlyCostLimitUSD, _ = v.(float64)
	}
	if v, ok := cfg["channel_overrides"]; ok {
		if overrides, ok := v.(map[string]any); ok {
			parsed.ChannelOverrides = make(map[string]*config.ChannelRateLimit)
			for chID, raw := range overrides {
				if m, ok := raw.(map[string]any); ok {
					ov := &config.ChannelRateLimit{}
					if rv, ok := m["rpm"]; ok {
						ov.RPM, _ = toInt(rv)
					}
					if rv, ok := m["tpm"]; ok {
						ov.TPM, _ = toInt(rv)
					}
					if rv, ok := m["min_interval_ms"]; ok {
						ov.MinIntervalMs, _ = toInt(rv)
					}
					if rv, ok := m["max_concurrent"]; ok {
						ov.MaxConcurrent, _ = toInt(rv)
					}
					parsed.ChannelOverrides[chID] = ov
				}
			}
		}
	}
	return a.configSvc.SetRateLimitConfig(parsed)
}

// GetKeyQuotaStatus returns the monthly quota status of the local access token.
// The quota status is persisted in ~/.seasagi/key_quotas.json, so used amount does not reset after a restart.
func (a *App) GetKeyQuotaStatus() map[string]any {
	limit, used, configured := a.gatewaySvc.KeyQuotaStatus()
	return map[string]any{
		"configured":        configured,
		"monthly_limit_usd": limit,
		"used_usd":          used,
	}
}

// SetKeyQuota sets the monthly USD quota of the local access token (0 means unlimited).
func (a *App) SetKeyQuota(monthlyLimitUSD float64) error {
	if monthlyLimitUSD < 0 {
		return fmt.Errorf("monthly_limit_usd must be >= 0")
	}
	a.gatewaySvc.SetKeyQuota(monthlyLimitUSD)
	return nil
}

// RemoveKeyQuota removes the quota limit of the local access token.
func (a *App) RemoveKeyQuota() error {
	a.gatewaySvc.RemoveKeyQuota()
	return nil
}
