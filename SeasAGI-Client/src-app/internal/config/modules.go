package config

import (
	"errors"
	"fmt"
)

// MAG-13: static built-in module switches.

// Built-in module identifiers.
const (
	ModuleCache     = "cache"
	ModuleGuardrail = "guardrail"
	ModuleTelemetry = "telemetry"
	ModuleAlerting  = "alerting"
)

// ModuleConfigVersion is the current schema version of the module config.
const ModuleConfigVersion = 1

var (
	// ErrInvalidModuleConfigVersion is returned when a module config carries an
	// unsupported schema version.
	ErrInvalidModuleConfigVersion = errors.New("config: invalid module config version")
	// ErrUnknownModule is returned when a module config references an unknown module.
	ErrUnknownModule = errors.New("config: unknown module")
)

// ModuleConfig is the externally configured module switch payload.
type ModuleConfig struct {
	Version int             `json:"version"`
	Modules map[string]bool `json:"modules,omitempty"`
}

// ModuleSwitch is the resolved enabled state of the built-in modules.
type ModuleSwitch struct {
	Cache     bool `json:"cache"`
	Guardrail bool `json:"guardrail"`
	Telemetry bool `json:"telemetry"`
	Alerting  bool `json:"alerting"`
	// Forced reports that the guardrail module was requested off but kept on.
	Forced bool `json:"forced"`
	// Warnings lists safety corrections applied while resolving the states.
	Warnings []string `json:"warnings,omitempty"`
}

// ValidateModuleConfig reports whether the module config is well-formed.
func ValidateModuleConfig(cfg ModuleConfig) error {
	if cfg.Version != ModuleConfigVersion {
		return fmt.Errorf("%w: got %d, want %d", ErrInvalidModuleConfigVersion, cfg.Version, ModuleConfigVersion)
	}
	for name := range cfg.Modules {
		if !isKnownModule(name) {
			return fmt.Errorf("%w: %s", ErrUnknownModule, name)
		}
	}
	return nil
}

func isKnownModule(name string) bool {
	switch name {
	case ModuleCache, ModuleGuardrail, ModuleTelemetry, ModuleAlerting:
		return true
	default:
		return false
	}
}

// ModuleStates resolves the module switch states. With no requested config the
// states are derived from the existing settings; an optional requested config is
// applied on top, with the security guardrail module protected from disabling.
// Invalid configs fall back to safe defaults (guardrail and cache on).
func ModuleStates(settings AppConfig, requested ...ModuleConfig) ModuleSwitch {
	states := defaultModuleStates(settings)
	if len(requested) == 0 {
		return states
	}
	req := requested[0]
	if err := ValidateModuleConfig(req); err != nil {
		states.Warnings = append(states.Warnings, fmt.Sprintf("invalid module config (%v); falling back to safe defaults", err))
		return states
	}
	for name, enabled := range req.Modules {
		switch name {
		case ModuleCache:
			states.Cache = enabled
		case ModuleTelemetry:
			states.Telemetry = enabled
		case ModuleAlerting:
			states.Alerting = enabled
		case ModuleGuardrail:
			if !enabled {
				states.Guardrail = true
				states.Forced = true
				states.Warnings = append(states.Warnings, "guardrail is a security module and cannot be disabled; forced on")
			}
		}
	}
	return states
}

// defaultModuleStates maps the existing settings to safe module defaults.
func defaultModuleStates(settings AppConfig) ModuleSwitch {
	cache := true
	if settings.ResponseCache != nil {
		cache = settings.ResponseCache.Enabled
	}
	return ModuleSwitch{
		Cache:     cache,
		Guardrail: true,
		Telemetry: settings.AnalyticsEnabled,
		Alerting:  settings.RateLimit != nil && settings.RateLimit.MonthlyCostLimitUSD > 0,
	}
}

// ModuleStates returns the resolved module states for the current settings and
// any requested module config. The guardrail module is always reported on, and
// forced/warnings surface any safety correction that was applied.
func (s *Service) ModuleStates() ModuleSwitch {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.moduleConfig == nil {
		return ModuleStates(s.config)
	}
	return ModuleStates(s.config, *s.moduleConfig)
}

// SetModuleConfig validates and applies a requested module switch payload. An
// unsupported schema version or unknown module is rejected. Disabling the
// guardrail module is never accepted: it is forced back on and reported through
// Forced/Warnings in the returned states.
func (s *Service) SetModuleConfig(req ModuleConfig) (ModuleSwitch, error) {
	if err := ValidateModuleConfig(req); err != nil {
		return ModuleSwitch{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moduleConfig = &req
	return ModuleStates(s.config, req), nil
}
