package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/entitlement"
)

// entitlementCachePath returns the entitlement cache location; placed in a hidden directory under the user's home, alongside config/logs.
func entitlementCachePath() string {
	return filepath.Join(mustHomeDir(), ".seasagi", "entitlement.json")
}

// initEntitlement initializes the entitlement service: loads the signature-verified cache and wires platform requests to the auth service.
func (a *App) initEntitlement() {
	svc := entitlement.NewService(entitlementCachePath())
	svc.SetFetcher(func(ctx context.Context) ([]byte, error) {
		if a.authSvc == nil {
			return nil, entitlement.ErrNotLoggedIn
		}
		return a.authSvc.FetchClientLicense(ctx)
	})
	_ = svc.LoadCache()
	a.entitlementSvc = svc
}

// GetEntitlement returns the current entitlement snapshot (capabilities, plan, expiry, and whether it is signature-verified).
func (a *App) GetEntitlement() entitlement.Snapshot {
	if a.entitlementSvc == nil {
		return entitlement.LocalSnapshot()
	}
	return a.entitlementSvc.Snapshot()
}

// RefreshEntitlement actively fetches the latest entitlement; returns the current snapshot and an error when not logged in or on network failure.
func (a *App) RefreshEntitlement() (entitlement.Snapshot, error) {
	if a.entitlementSvc == nil {
		return entitlement.LocalSnapshot(), entitlement.ErrNoFetcher
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.entitlementSvc.Refresh(ctx)
}

// HasCapability lets the frontend query whether a single capability is authorized.
func (a *App) HasCapability(capability string) bool {
	if a.entitlementSvc == nil {
		return false
	}
	return a.entitlementSvc.Has(capability)
}
