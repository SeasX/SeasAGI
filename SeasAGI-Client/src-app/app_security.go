package main

import (
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/security"
)

// === ENH-5 内容治理 / ENH-6 响应缓存：对外绑定 ===

// GetSecurityConfig 返回当前内容治理配置。
func (a *App) GetSecurityConfig() config.SecurityConfig {
	return a.configSvc.GetSecurityConfig()
}

// SetSecurityConfig 保存内容治理配置。
func (a *App) SetSecurityConfig(cfg config.SecurityConfig) error {
	return a.configSvc.SetSecurityConfig(cfg)
}

// GetGuardrailHits 返回最近的内容治理命中（已脱敏，倒序）。
func (a *App) GetGuardrailHits(limit int) []security.Finding {
	if a.gatewaySvc == nil {
		return nil
	}
	return a.gatewaySvc.GuardrailHits(limit)
}

// GetResponseCacheConfig 返回响应缓存配置。
func (a *App) GetResponseCacheConfig() config.ResponseCacheConfig {
	return a.configSvc.GetResponseCacheConfig()
}

// SetResponseCacheConfig 保存响应缓存配置。
func (a *App) SetResponseCacheConfig(cfg config.ResponseCacheConfig) error {
	return a.configSvc.SetResponseCacheConfig(cfg)
}

// GetResponseCacheStats 返回缓存命中率与节省统计。
func (a *App) GetResponseCacheStats() gateway.ResponseCacheStats {
	if a.gatewaySvc == nil {
		return gateway.ResponseCacheStats{}
	}
	return a.gatewaySvc.ResponseCacheStats()
}

// ResetResponseCache 清空缓存与统计。
func (a *App) ResetResponseCache() {
	if a.gatewaySvc != nil {
		a.gatewaySvc.ResetResponseCache()
	}
}
