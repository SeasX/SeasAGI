package config

import (
	"errors"
	"testing"
)

func TestModuleStatesDefaults(t *testing.T) {
	states := ModuleStates(AppConfig{})
	if !states.Cache {
		t.Error("cache should default on")
	}
	if !states.Guardrail {
		t.Error("guardrail should default on")
	}
	if states.Telemetry {
		t.Error("telemetry should default off")
	}
	if states.Forced {
		t.Error("forced should be false by default")
	}
	if len(states.Warnings) != 0 {
		t.Errorf("expected no warnings, got %v", states.Warnings)
	}
}

func TestModuleStatesGuardrailCannotBeDisabled(t *testing.T) {
	states := ModuleStates(AppConfig{}, ModuleConfig{
		Version: ModuleConfigVersion,
		Modules: map[string]bool{ModuleGuardrail: false},
	})
	if !states.Guardrail {
		t.Fatal("guardrail must stay on")
	}
	if !states.Forced {
		t.Fatal("expected forced=true when guardrail disable was requested")
	}
	if len(states.Warnings) == 0 {
		t.Fatal("expected a warning about enforced guardrail")
	}
}

func TestModuleStatesInvalidVersionFallsBackToSafeDefaults(t *testing.T) {
	states := ModuleStates(AppConfig{}, ModuleConfig{
		Version: ModuleConfigVersion + 99,
		Modules: map[string]bool{ModuleCache: false, ModuleGuardrail: false},
	})
	if !states.Cache {
		t.Fatal("cache should fall back to on")
	}
	if !states.Guardrail {
		t.Fatal("guardrail should fall back to on")
	}
	if states.Forced {
		t.Fatal("invalid config should not mark forced")
	}
	if len(states.Warnings) == 0 {
		t.Fatal("expected a warning about invalid config")
	}
}

func TestModuleStatesOrdinaryModulesCanBeDisabled(t *testing.T) {
	settings := AppConfig{
		AnalyticsEnabled: true,
		RateLimit:        &RateLimitConfig{MonthlyCostLimitUSD: 10},
	}

	before := ModuleStates(settings)
	if !before.Telemetry || !before.Alerting {
		t.Fatalf("expected telemetry/alerting on from settings, got %+v", before)
	}

	after := ModuleStates(settings, ModuleConfig{
		Version: ModuleConfigVersion,
		Modules: map[string]bool{ModuleTelemetry: false, ModuleAlerting: false},
	})
	if after.Telemetry || after.Alerting {
		t.Fatalf("ordinary modules should be disabled, got %+v", after)
	}
	if !after.Guardrail || !after.Cache {
		t.Fatalf("safety modules should remain on, got %+v", after)
	}
}

func TestServiceModuleStatesDefaults(t *testing.T) {
	svc := newTestService(t)

	states := svc.ModuleStates()
	if !states.Guardrail {
		t.Fatal("guardrail should be on after loading settings")
	}
	if !states.Cache {
		t.Fatal("cache should default on")
	}
	if states.Forced {
		t.Fatal("forced should be false without a requested config")
	}
}

func TestServiceSetModuleConfigForcesGuardrailOn(t *testing.T) {
	svc := newTestService(t)

	states, err := svc.SetModuleConfig(ModuleConfig{
		Version: ModuleConfigVersion,
		Modules: map[string]bool{ModuleGuardrail: false},
	})
	if err != nil {
		t.Fatalf("SetModuleConfig returned error: %v", err)
	}
	if !states.Guardrail {
		t.Fatal("guardrail must stay on after a disable request")
	}
	if !states.Forced {
		t.Fatal("expected forced=true for the guardrail correction")
	}
	if len(states.Warnings) == 0 {
		t.Fatal("expected a warning for the forced guardrail")
	}
	if current := svc.ModuleStates(); !current.Guardrail || !current.Forced {
		t.Fatalf("service must keep the guardrail on, got %+v", current)
	}
}

func TestServiceSetModuleConfigRejectsInvalidVersion(t *testing.T) {
	svc := newTestService(t)

	_, err := svc.SetModuleConfig(ModuleConfig{
		Version: ModuleConfigVersion + 99,
		Modules: map[string]bool{ModuleGuardrail: false},
	})
	if !errors.Is(err, ErrInvalidModuleConfigVersion) {
		t.Fatalf("expected ErrInvalidModuleConfigVersion, got %v", err)
	}
	// A rejected config must not change the resolved safe defaults.
	states := svc.ModuleStates()
	if !states.Guardrail || !states.Cache {
		t.Fatalf("expected safe defaults after rejection, got %+v", states)
	}
}

func TestValidateModuleConfig(t *testing.T) {
	if err := ValidateModuleConfig(ModuleConfig{Version: ModuleConfigVersion}); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
	if err := ValidateModuleConfig(ModuleConfig{Version: 0}); err == nil {
		t.Fatal("expected error for zero version")
	}
	if err := ValidateModuleConfig(ModuleConfig{
		Version: ModuleConfigVersion,
		Modules: map[string]bool{"bogus": true},
	}); err == nil {
		t.Fatal("expected error for unknown module")
	}
}
