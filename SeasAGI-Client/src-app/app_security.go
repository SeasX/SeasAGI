package main

import (
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/security"
)

// === ENH-5 content governance / ENH-6 response cache: external bindings ===

// GetSecurityConfig returns the current content governance config.
func (a *App) GetSecurityConfig() config.SecurityConfig {
	return a.configSvc.GetSecurityConfig()
}

// SetSecurityConfig saves the content governance config.
func (a *App) SetSecurityConfig(cfg config.SecurityConfig) error {
	return a.configSvc.SetSecurityConfig(cfg)
}

// GetGuardrailHits returns the recent content governance hits (redacted, newest first).
func (a *App) GetGuardrailHits(limit int) []security.Finding {
	if a.gatewaySvc == nil {
		return nil
	}
	return a.gatewaySvc.GuardrailHits(limit)
}

// GetResponseCacheConfig returns the response cache config.
func (a *App) GetResponseCacheConfig() config.ResponseCacheConfig {
	return a.configSvc.GetResponseCacheConfig()
}

// SetResponseCacheConfig saves the response cache config.
func (a *App) SetResponseCacheConfig(cfg config.ResponseCacheConfig) error {
	return a.configSvc.SetResponseCacheConfig(cfg)
}

// GetResponseCacheStats returns the cache hit rate and savings statistics.
func (a *App) GetResponseCacheStats() gateway.ResponseCacheStats {
	if a.gatewaySvc == nil {
		return gateway.ResponseCacheStats{}
	}
	return a.gatewaySvc.ResponseCacheStats()
}

// ResetResponseCache clears the cache and statistics.
func (a *App) ResetResponseCache() {
	if a.gatewaySvc != nil {
		a.gatewaySvc.ResetResponseCache()
	}
}
