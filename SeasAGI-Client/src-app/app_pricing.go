package main

import (
	"context"
	"fmt"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// manualPriceSyncBudget bounds the "update prices now" button on top of the
// per-request timeout, so a stuck mirror never hangs the UI call.
const manualPriceSyncBudget = 5 * time.Minute

// setPricingSyncer injects the runtime model price syncer.
func (a *App) setPricingSyncer(s *usage.PricingSyncer) {
	a.pricingSyncer = s
}

// pricingSyncSettings converts the persisted config into the syncer's config.
func pricingSyncSettings(cfg config.PricingSyncConfig) usage.PricingSyncConfig {
	return usage.PricingSyncConfig{
		Enabled:  cfg.Enabled,
		URL:      cfg.URL,
		Interval: time.Duration(cfg.IntervalHours) * time.Hour,
		Timeout:  time.Duration(cfg.TimeoutSeconds) * time.Second,
	}
}

// GetPricingSyncStatus returns the model price sync state: last update time,
// source, model counts per layer and the last error.
func (a *App) GetPricingSyncStatus() usage.PricingSyncStatus {
	if a.pricingSyncer == nil {
		cfg := a.configSvc.GetPricingSyncConfig()
		return usage.PricingSyncStatus{
			AutoSyncEnabled:    cfg.Enabled,
			IntervalHours:      cfg.IntervalHours,
			StaticModelCount:   usage.StaticModelCount(),
			OverrideModelCount: usage.DefaultCatalog.OverrideCount(),
		}
	}
	return a.pricingSyncer.Status()
}

// SyncModelPricesNow fetches the latest model prices immediately (the manual
// "update prices now" button). It works even when automatic sync is off.
func (a *App) SyncModelPricesNow() (usage.PricingSyncStatus, error) {
	if a.pricingSyncer == nil {
		return usage.PricingSyncStatus{}, fmt.Errorf("price sync is not available")
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, manualPriceSyncBudget)
	defer cancel()
	return a.pricingSyncer.SyncNow(ctx)
}

// GetPricingSyncConfig returns the automatic price sync settings.
func (a *App) GetPricingSyncConfig() config.PricingSyncConfig {
	return a.configSvc.GetPricingSyncConfig()
}

// SetPricingSyncConfig saves the automatic price sync settings and re-plans the
// scheduler immediately (turning it off stops all background network access).
func (a *App) SetPricingSyncConfig(cfg config.PricingSyncConfig) (usage.PricingSyncStatus, error) {
	if err := a.configSvc.SetPricingSyncConfig(cfg); err != nil {
		return usage.PricingSyncStatus{}, err
	}
	if a.pricingSyncer != nil {
		a.pricingSyncer.SetConfig(pricingSyncSettings(a.configSvc.GetPricingSyncConfig()))
	}
	return a.GetPricingSyncStatus(), nil
}
