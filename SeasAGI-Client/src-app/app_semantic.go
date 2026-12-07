package main

import "github.com/SeasAGI/SeasAGI-Client/internal/config"

// GetSemanticRouting returns the current semantic routing config (disabled by default).
func (a *App) GetSemanticRouting() config.SemanticRoutingConfig {
	if a.configSvc == nil {
		return config.SemanticRoutingConfig{}
	}
	return a.configSvc.GetSemanticRouting()
}

// SetSemanticRouting saves the semantic routing config; empty fields are normalized to safe defaults by the config layer.
func (a *App) SetSemanticRouting(cfg config.SemanticRoutingConfig) error {
	if a.configSvc == nil {
		return nil
	}
	return a.configSvc.SetSemanticRouting(cfg)
}
