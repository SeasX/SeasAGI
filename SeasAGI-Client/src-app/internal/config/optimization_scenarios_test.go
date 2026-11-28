package config

import "testing"

func TestOptimizationScenariosDefaults(t *testing.T) {
	svc := newTestService(t)
	active, scenarios := svc.GetOptimizationScenarios()
	if active != "" {
		t.Errorf("active = %q, want empty by default", active)
	}
	if len(scenarios) != 5 {
		t.Fatalf("scenarios = %d, want 5", len(scenarios))
	}
	for _, sc := range scenarios {
		if sc.ComboName == "" {
			t.Errorf("scenario %s has no default combo", sc.TaskType)
		}
		if len(sc.SystemPrompt) < 10 {
			t.Errorf("scenario %s has no meaningful system prompt", sc.TaskType)
		}
	}
}

func TestSetActiveOptimizationScenario(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetActiveOptimizationScenario("tool_call"); err != nil {
		t.Fatalf("set active: %v", err)
	}
	active, _ := svc.GetOptimizationScenarios()
	if active != "tool_calling" {
		t.Errorf("active = %q, want normalized tool_calling", active)
	}
	cfg := svc.GetOptimizationConfig()
	sc, ok := ActiveOptimizationScenario(&cfg)
	if !ok || sc.TaskType != "tool_calling" {
		t.Errorf("ActiveOptimizationScenario = %#v, %v", sc, ok)
	}

	if err := svc.SetActiveOptimizationScenario(""); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if active, _ := svc.GetOptimizationScenarios(); active != "" {
		t.Errorf("active = %q, want empty after disable", active)
	}
	if err := svc.SetActiveOptimizationScenario("unknown_task"); err == nil {
		t.Error("expected error for unknown scenario")
	}
}

func TestUpdateAndResetOptimizationScenario(t *testing.T) {
	svc := newTestService(t)
	updated, err := svc.UpdateOptimizationScenario(OptimizationScenario{
		TaskType:     "structured_output",
		ComboName:    "my-json-combo",
		SystemPrompt: "只输出 JSON",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.ComboName != "my-json-combo" {
		t.Errorf("combo = %q", updated.ComboName)
	}
	_, scenarios := svc.GetOptimizationScenarios()
	for _, sc := range scenarios {
		if sc.TaskType == "structured_output" {
			if sc.ComboName != "my-json-combo" || sc.SystemPrompt != "只输出 JSON" {
				t.Errorf("persisted scenario = %#v", sc)
			}
		}
	}

	reset, err := svc.ResetOptimizationScenario("structured_output")
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if reset.ComboName != "fast-cheap-fallback" || reset.SystemPrompt == "只输出 JSON" {
		t.Errorf("reset scenario = %#v, want defaults", reset)
	}

	if _, err := svc.UpdateOptimizationScenario(OptimizationScenario{TaskType: "structured_output", SystemPrompt: string(make([]byte, maxOptimizationPromptLen+1))}); err == nil {
		t.Error("expected prompt length error")
	}
}
