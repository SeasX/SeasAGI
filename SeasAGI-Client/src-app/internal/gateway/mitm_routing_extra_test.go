package gateway

// mitm_routing.go supplemental tests: covers enterprise rule merging and the write results of each action type.

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

func withEnterpriseRoutingRules(t *testing.T, rules []config.MITMRoutingRule) {
	t.Helper()
	orig := enterpriseRoutingRulesFn
	enterpriseRoutingRulesFn = func() []config.MITMRoutingRule { return rules }
	t.Cleanup(func() { enterpriseRoutingRulesFn = orig })
}

func TestEffectiveMITMRoutingWithoutEnterpriseRules(t *testing.T) {
	withEnterpriseRoutingRules(t, nil)

	cfg := config.MITMRoutingConfig{
		Enabled: true,
		Rules:   []config.MITMRoutingRule{{ID: "local-1", Enabled: true}},
	}
	got := effectiveMITMRouting(cfg)
	if len(got.Rules) != 1 || got.Rules[0].ID != "local-1" {
		t.Fatalf("config must be returned unchanged: %+v", got)
	}
}

func TestEffectiveMITMRoutingMergesEnterpriseLast(t *testing.T) {
	withEnterpriseRoutingRules(t, []config.MITMRoutingRule{
		{ID: "ent-1", Enabled: true, Source: config.MITMRuleSourceEnterprise},
	})

	cfg := config.MITMRoutingConfig{
		Enabled: true,
		Rules:   []config.MITMRoutingRule{{ID: "local-1", Enabled: true}},
	}
	got := effectiveMITMRouting(cfg)
	if len(got.Rules) != 2 || got.Rules[0].ID != "local-1" || got.Rules[1].ID != "ent-1" {
		t.Fatalf("unexpected merge order: %+v", got.Rules)
	}
	// Merging must not modify the rule slice passed in by the caller
	if len(cfg.Rules) != 1 {
		t.Fatalf("input config rules must not be mutated, got %d rules", len(cfg.Rules))
	}
}

func TestResolveMITMRouteSkipsNonMatchingRule(t *testing.T) {
	cfg := config.MITMRoutingConfig{
		Enabled:       true,
		DefaultAction: config.MITMActionPassThrough,
		Rules: []config.MITMRoutingRule{
			{ID: "other-target", Enabled: true, Priority: 1, TargetID: "other", Action: config.MITMActionCombo, ComboName: "Nope"},
		},
	}
	got := resolveMITMRoute(mitmHeader("cursor", "/v1/chat/completions"), cfg, "gpt-4o")
	if got.Matched || got.ResolvedTarget != "" {
		t.Fatalf("non-matching rule must fall through to default passthrough: %+v", got)
	}
}

func TestApplyMITMActionVariants(t *testing.T) {
	constraints := map[string]any{"max_price": 2.0}

	var combo mitmDecision
	applyMITMAction(&combo, config.MITMActionCombo, "Combo-X", "", "", constraints, "rule-combo")
	if !combo.Matched || combo.ResolvedTarget != "Combo-X" || combo.RuleID != "rule-combo" {
		t.Fatalf("unexpected combo decision: %+v", combo)
	}
	if combo.Constraints["max_price"] != 2.0 {
		t.Fatalf("combo constraints not carried: %+v", combo)
	}

	var model mitmDecision
	applyMITMAction(&model, config.MITMActionModel, "", "logical-model", "", nil, "rule-model")
	if !model.Matched || model.ResolvedTarget != "logical-model" {
		t.Fatalf("unexpected model decision: %+v", model)
	}

	var asset mitmDecision
	applyMITMAction(&asset, config.MITMActionMarketAsset, "", "", "grant-1", constraints, "rule-asset")
	if !asset.Matched || asset.GrantID != "grant-1" || asset.ResolvedTarget != "" {
		t.Fatalf("market asset must set grant without rewriting model: %+v", asset)
	}
	if asset.Constraints["max_price"] != 2.0 {
		t.Fatalf("market asset constraints not carried: %+v", asset)
	}

	var passthrough mitmDecision
	applyMITMAction(&passthrough, config.MITMActionPassThrough, "", "", "", nil, "rule-pass")
	if passthrough.Matched || passthrough.ResolvedTarget != "" || passthrough.GrantID != "" {
		t.Fatalf("passthrough must not rewrite: %+v", passthrough)
	}
	if passthrough.RuleID != "rule-pass" {
		t.Fatalf("passthrough should record rule id: %+v", passthrough)
	}
}
