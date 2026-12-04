package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/entitlement"
)

// entitlementCachePath 返回授权缓存位置；与配置/日志同置于用户目录下的隐藏目录。
func entitlementCachePath() string {
	return filepath.Join(mustHomeDir(), ".seasagi", "entitlement.json")
}

// initEntitlement 初始化授权服务：加载已验签缓存，并把平台请求接到 auth 服务。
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

// GetEntitlement 返回当前授权快照（含能力、套餐、到期时间与是否已验签）。
func (a *App) GetEntitlement() entitlement.Snapshot {
	if a.entitlementSvc == nil {
		return entitlement.LocalSnapshot()
	}
	return a.entitlementSvc.Snapshot()
}

// RefreshEntitlement 主动拉取最新授权；未登录或网络失败时返回当前快照与错误。
func (a *App) RefreshEntitlement() (entitlement.Snapshot, error) {
	if a.entitlementSvc == nil {
		return entitlement.LocalSnapshot(), entitlement.ErrNoFetcher
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.entitlementSvc.Refresh(ctx)
}

// HasCapability 供前端查询单个能力是否已授权。
func (a *App) HasCapability(capability string) bool {
	if a.entitlementSvc == nil {
		return false
	}
	return a.entitlementSvc.Has(capability)
}
