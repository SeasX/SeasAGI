package config

import (
	"path/filepath"
	"testing"
)

func newComboValidationService(t *testing.T) *Service {
	t.Helper()
	return NewServiceWithPath(AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
}

func TestSaveModelComboRejectsUnknownEnums(t *testing.T) {
	svc := newComboValidationService(t)
	cases := []ModelCombo{
		{Name: "bad-strategy", Strategy: "smortest", Steps: []ModelComboStep{{Model: "m"}}},
		{Name: "bad-quick", Strategy: "fallback", QuickStrategy: "yolo_first", Steps: []ModelComboStep{{Model: "m"}}},
		{Name: "bad-policy", Strategy: "fallback", Steps: []ModelComboStep{{Model: "m", SelectionPolicy: "vibes"}}},
		{Name: "bad-role", Strategy: "fallback", Steps: []ModelComboStep{{Model: "m", StepRole: "hero"}}},
		{Name: "bad-status", Strategy: "fallback", Status: "limbo", Steps: []ModelComboStep{{Model: "m"}}},
		{Name: "tiered-no-tiers", Strategy: "tiered", Steps: []ModelComboStep{{Model: "m"}}},
		{Name: "bad-tier", Strategy: "tiered", Steps: []ModelComboStep{{Model: "m"}}, Tiers: map[string]ComboTier{"extreme": {Steps: []ModelComboStep{{Model: "m"}}}}},
	}
	for _, c := range cases {
		if err := svc.SaveModelCombo(c); err == nil {
			t.Fatalf("%s: saved without error, want validation failure", c.Name)
		}
	}
}

func TestSaveModelComboAcceptsTieredAndFreeFirst(t *testing.T) {
	svc := newComboValidationService(t)
	combo := ModelCombo{
		Name: "tiered-ok", Strategy: "tiered", StickyUses: 1,
		Steps: []ModelComboStep{{Model: "mid"}},
		Tiers: map[string]ComboTier{
			"simple": {Steps: []ModelComboStep{{Model: "flash", SelectionPolicy: "free_first"}}},
		},
	}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatalf("tiered combo rejected: %v", err)
	}
}

func TestSaveModelComboQuickStrategyConstraints(t *testing.T) {
	svc := newComboValidationService(t)
	combo := ModelCombo{
		Name: "constrained", Strategy: "round_robin", QuickStrategy: "quality_first",
		Steps: []ModelComboStep{{Model: "a"}, {Model: "b"}},
		TaskProfile: map[string]any{"combo_constraints": map[string]any{
			"allowed_strategies": []any{"fallback"},
			"min_steps":          float64(2),
			"max_steps":          float64(3),
		}},
	}
	if err := svc.SaveModelCombo(combo); err == nil {
		t.Fatal("strategy outside allowed_strategies saved without error")
	}
	combo.Strategy = "fallback"
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatalf("valid constrained combo rejected: %v", err)
	}
	combo.Name = "too-many"
	combo.Steps = append(combo.Steps, ModelComboStep{Model: "c"}, ModelComboStep{Model: "d"})
	if err := svc.SaveModelCombo(combo); err == nil {
		t.Fatal("step count above max_steps saved without error")
	}
}

func TestGetModelComboForRuntimeSkipsArchived(t *testing.T) {
	svc := newComboValidationService(t)
	combo := ModelCombo{Name: "arch", Strategy: "fallback", Status: "archived", Steps: []ModelComboStep{{Model: "m"}}}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.GetModelCombo("arch"); !ok {
		t.Fatal("archived combo should still be listed/fetchable")
	}
	if _, ok := svc.GetModelComboForRuntime("arch"); ok {
		t.Fatal("archived combo must not resolve for runtime routing")
	}
}

func TestGetModelComboMatchesLogicalNameAndID(t *testing.T) {
	svc := newComboValidationService(t)
	combo := ModelCombo{Name: "display", LogicalName: "writer-prod", ComboID: "cmb_123", Strategy: "fallback", Steps: []ModelComboStep{{Model: "m"}}}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"display", "writer-prod", "cmb_123"} {
		if _, ok := svc.GetModelCombo(key); !ok {
			t.Fatalf("GetModelCombo(%q) not found", key)
		}
	}
}

func TestChannelCostFor(t *testing.T) {
	free := Channel{ChannelID: "free-x", ProviderSpecificConfig: map[string]string{"free_source": "token_market"}}
	if got := ChannelCostFor(free, "gpt-4o"); got != 0 {
		t.Fatalf("free channel cost = %v, want 0", got)
	}
	priced := Channel{ChannelID: "paid", PricePerMTokens: 2.5}
	if got := ChannelCostFor(priced, "gpt-4o"); got != 2.5 {
		t.Fatalf("channel price = %v, want 2.5", got)
	}
	plain := Channel{ChannelID: "plain"}
	if got := ChannelCostFor(plain, "gpt-4o"); got != modelCost("gpt-4o") {
		t.Fatalf("fallback cost = %v, want model cost %v", got, modelCost("gpt-4o"))
	}
	if !IsFreeChannel(Channel{ChannelID: "free-abc"}) {
		t.Fatal("free- prefixed channel id should count as free")
	}
}
