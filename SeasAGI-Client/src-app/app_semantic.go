package main

import "github.com/SeasAGI/SeasAGI-Client/internal/config"

// GetSemanticRouting 返回当前语义路由配置（默认关闭）。
func (a *App) GetSemanticRouting() config.SemanticRoutingConfig {
	if a.configSvc == nil {
		return config.SemanticRoutingConfig{}
	}
	return a.configSvc.GetSemanticRouting()
}

// SetSemanticRouting 保存语义路由配置；空字段由配置层归一化为安全默认值。
func (a *App) SetSemanticRouting(cfg config.SemanticRoutingConfig) error {
	if a.configSvc == nil {
		return nil
	}
	return a.configSvc.SetSemanticRouting(cfg)
}
