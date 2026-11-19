package routing

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// ---------------------------------------------------------------------------
// NormalizeStrategyPref: UI/cloud aliases → route-scoring standard form (fixes the strategy spelling gap)
// ---------------------------------------------------------------------------

func TestNormalizeStrategyPref(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"cost_first", "cost-first"},
		{"COST_FIRST", "cost-first"},
		{" speed_first ", "speed-first"},
		{"stable_first", "stability-first"},
		{"stable-first", "stability-first"},
		{"stability-first", "stability-first"},
		{"quality_first", "quality-first"},
		{"quality-first", "quality-first"},
		{"balanced", "balanced"},
		{"tools_first", "tools-first"},
		{"cloud-only-alias", "cloud-only-alias"}, // Unrecognized values are returned as-is after normalization (treated as balanced)
	}
	for _, tc := range cases {
		if got := NormalizeStrategyPref(tc.in); got != tc.want {
			t.Errorf("NormalizeStrategyPref(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// Aliases actually produced by the UI must genuinely affect routing order (regression: previously
// cost_first/stable_first/speed_first never took effect due to the spelling gap)
// ---------------------------------------------------------------------------

func TestApplyIntentRouting_UIStrategyAliases(t *testing.T) {
	r := &Resolver{}

	// cost_first (UI underscore spelling) + code_logic: DeepSeek should rank before GPT-4o (+35+15 vs 0)
	steps := stepsFor("gpt-4o", "deepseek-chat")
	ordered, err := r.applyIntentRouting(steps, &IntentContext{
		Scenario: "code_logic", RequiredIQ: "balanced", SecurityLevel: "public",
	}, "cost_first")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ordered[0].UpstreamModel, "deepseek") {
		t.Errorf("cost_first: first = %q, want deepseek first", ordered[0].UpstreamModel)
	}

	// stable_first: research_audit has no scenario bonus; the +15 stability bonus puts Sonnet ahead of mini
	steps = stepsFor("gpt-4o-mini", "claude-3.5-sonnet")
	ordered, err = r.applyIntentRouting(steps, &IntentContext{
		Scenario: "research_audit", SecurityLevel: "public",
	}, "stable_first")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ordered[0].UpstreamModel, "sonnet") {
		t.Errorf("stable_first: first = %q, want sonnet first", ordered[0].UpstreamModel)
	}

	// quality_first: treated the same as stability-first; Sonnet should rank before mini
	steps = stepsFor("gpt-4o-mini", "claude-3.5-sonnet")
	ordered, err = r.applyIntentRouting(steps, &IntentContext{
		Scenario: "research_audit", SecurityLevel: "public",
	}, "quality_first")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ordered[0].UpstreamModel, "sonnet") {
		t.Errorf("quality_first: first = %q, want sonnet first", ordered[0].UpstreamModel)
	}

	// speed_first: Flash's +15 should exceed the bonus-free Sonnet
	steps = stepsFor("claude-3.5-sonnet", "gemini-2.0-flash")
	ordered, err = r.applyIntentRouting(steps, &IntentContext{
		Scenario: "research_audit", SecurityLevel: "public",
	}, "speed_first")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ordered[0].UpstreamModel, "flash") {
		t.Errorf("speed_first: first = %q, want flash first", ordered[0].UpstreamModel)
	}

	// balanced: no strategy bonus, keep the original order
	steps = stepsFor("command-r", "mistral-large")
	ordered, err = r.applyIntentRouting(steps, &IntentContext{
		Scenario: "research_audit", SecurityLevel: "public",
	}, "balanced")
	if err != nil {
		t.Fatal(err)
	}
	if ordered[0].UpstreamModel != "command-r" || ordered[1].UpstreamModel != "mistral-large" {
		t.Errorf("balanced: order = [%s, %s], want original order", ordered[0].UpstreamModel, ordered[1].UpstreamModel)
	}
}

// ---------------------------------------------------------------------------
// Combo end-to-end: combo.QuickStrategy (the UI-persisted value) drives the ResolveChatPlan ordering
// ---------------------------------------------------------------------------

func newComboTestService(t *testing.T) *config.Service {
	t.Helper()
	svc := config.NewServiceWithPath(config.AppConfig{RoutingStrategy: "fallback"}, filepath.Join(t.TempDir(), "config.json"))
	if _, err := svc.SaveCustomChannel(config.Channel{
		ChannelID: "ch-openai", ProviderType: "openai", DisplayName: "OpenAI",
		BaseURL: "https://openai.test", Enabled: true, Models: []string{"gpt-4o", "gpt-4o-mini"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveCustomChannel(config.Channel{
		ChannelID: "ch-deepseek", ProviderType: "deepseek", DisplayName: "DeepSeek",
		BaseURL: "https://deepseek.test", Enabled: true, Models: []string{"deepseek-chat"},
	}); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestResolveChatPlan_ComboQuickStrategyCostFirst(t *testing.T) {
	svc := newComboTestService(t)
	if err := svc.SaveModelCombo(config.ModelCombo{
		Name: "combo-cost", Strategy: "fallback", StickyUses: 1, QuickStrategy: "cost_first",
		Steps: []config.ModelComboStep{
			{Model: "gpt-4o"},
			{Model: "deepseek-chat"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	r := NewResolver(svc)
	intent := &IntentContext{Scenario: "code_logic", RequiredIQ: "balanced", SecurityLevel: "public"}
	planName, steps, err := r.ResolveChatPlan("combo-cost", "chat", intent)
	if err != nil {
		t.Fatal(err)
	}
	if planName != "combo-cost" {
		t.Fatalf("planName = %q, want combo-cost", planName)
	}
	if len(steps) != 2 {
		t.Fatalf("len(steps) = %d, want 2", len(steps))
	}
	if !strings.Contains(steps[0].UpstreamModel, "deepseek") {
		t.Errorf("first step = %q, want deepseek (cost_first via combo.QuickStrategy)", steps[0].UpstreamModel)
	}
	if steps[1].UpstreamModel != "gpt-4o" {
		t.Errorf("second step = %q, want gpt-4o", steps[1].UpstreamModel)
	}
}

func TestResolveChatPlan_ComboWithoutQuickStrategyKeepsOrder(t *testing.T) {
	svc := newComboTestService(t)
	if err := svc.SaveModelCombo(config.ModelCombo{
		Name: "combo-plain", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{
			{Model: "gpt-4o"},
			{Model: "deepseek-chat"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	r := NewResolver(svc)
	intent := &IntentContext{Scenario: "code_logic", RequiredIQ: "balanced", SecurityLevel: "public"}
	_, steps, err := r.ResolveChatPlan("combo-plain", "chat", intent)
	if err != nil {
		t.Fatal(err)
	}
	// Balanced (no quick strategy): no bonus differences in the code_logic scenario; keep the primary→backup original order
	if steps[0].UpstreamModel != "gpt-4o" {
		t.Errorf("first step = %q, want gpt-4o (original order)", steps[0].UpstreamModel)
	}
}

func TestResolveChatPlan_ComboQualityFirstAlias(t *testing.T) {
	svc := newComboTestService(t)
	if _, err := svc.SaveCustomChannel(config.Channel{
		ChannelID: "ch-anthropic", ProviderType: "anthropic", DisplayName: "Anthropic",
		BaseURL: "https://anthropic.test", Enabled: true, Models: []string{"claude-3.5-sonnet"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveModelCombo(config.ModelCombo{
		Name: "combo-quality", Strategy: "fallback", StickyUses: 1, QuickStrategy: "quality_first",
		Steps: []config.ModelComboStep{
			{Model: "gpt-4o-mini"},
			{Model: "claude-3.5-sonnet"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	r := NewResolver(svc)
	intent := &IntentContext{Scenario: "research_audit", RequiredIQ: "balanced", SecurityLevel: "public"}
	_, steps, err := r.ResolveChatPlan("combo-quality", "chat", intent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(steps[0].UpstreamModel, "sonnet") {
		t.Errorf("first step = %q, want sonnet (quality_first via combo.QuickStrategy)", steps[0].UpstreamModel)
	}
}
