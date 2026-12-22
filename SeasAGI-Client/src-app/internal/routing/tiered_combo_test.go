package routing

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

func tierChFree() config.Channel {
	return config.Channel{
		ChannelID: "ch-free", ProviderType: "deepseek", ChannelType: "custom", DisplayName: "Free",
		BaseURL: "https://free.test", Enabled: true, HealthStatus: "healthy",
		Models:                 []string{"flash-model", "mid-model", "top-model"},
		ProviderSpecificConfig: map[string]string{"free_source": "token_market"},
	}
}

func tierChPaid(id string, price float64) config.Channel {
	return config.Channel{
		ChannelID: id, ProviderType: "openai", ChannelType: "custom", DisplayName: id,
		BaseURL: "https://" + id + ".test", Enabled: true, HealthStatus: "healthy",
		Models: []string{"flash-model", "mid-model", "top-model"}, PricePerMTokens: price,
	}
}

func tieredCombo() config.ModelCombo {
	return config.ModelCombo{
		Name: "tiered-combo", Strategy: "tiered", StickyUses: 1,
		Steps: []config.ModelComboStep{{Model: "mid-model"}},
		Tiers: map[string]config.ComboTier{
			"simple":  {Steps: []config.ModelComboStep{{Model: "flash-model"}}},
			"medium":  {Steps: []config.ModelComboStep{{Model: "mid-model"}}},
			"complex": {Steps: []config.ModelComboStep{{Model: "top-model"}}},
		},
	}
}

func TestTieredComboSelectsTier(t *testing.T) {
	svc := newCoverageService(t, "fallback", tierChPaid("ch-paid", 5))
	if err := svc.SaveModelCombo(tieredCombo()); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	for tier, want := range map[string]string{"simple": "flash-model", "medium": "mid-model", "complex": "top-model"} {
		intent := &IntentContext{Complexity: tier, SessionKey: "sess-" + tier}
		_, steps, err := r.ResolveChatPlan("tiered-combo", "chat", intent)
		if err != nil {
			t.Fatal(err)
		}
		if len(steps) == 0 || steps[0].UpstreamModel != want {
			t.Fatalf("tier %s: first step = %v, want model %s", tier, steps, want)
		}
	}
}

func TestTieredComboSessionLock(t *testing.T) {
	svc := newCoverageService(t, "fallback", tierChPaid("ch-paid", 5))
	if err := svc.SaveModelCombo(tieredCombo()); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	first := &IntentContext{Complexity: "simple", SessionKey: "sess-lock"}
	_, steps, err := r.ResolveChatPlan("tiered-combo", "chat", first)
	if err != nil || len(steps) == 0 || steps[0].UpstreamModel != "flash-model" {
		t.Fatalf("first resolve: steps=%v err=%v", steps, err)
	}
	// Same session, harder follow-up: tier must not move mid-session.
	second := &IntentContext{Complexity: "complex", SessionKey: "sess-lock"}
	_, steps, err = r.ResolveChatPlan("tiered-combo", "chat", second)
	if err != nil || len(steps) == 0 || steps[0].UpstreamModel != "flash-model" {
		t.Fatalf("locked resolve: steps=%v err=%v, want flash-model kept", steps, err)
	}
	// Manual override voids the lock.
	r.ForgetTierSession("sess-lock", "tiered-combo")
	_, steps, err = r.ResolveChatPlan("tiered-combo", "chat", second)
	if err != nil || len(steps) == 0 || steps[0].UpstreamModel != "top-model" {
		t.Fatalf("after forget: steps=%v err=%v, want top-model", steps, err)
	}
}

func TestTieredComboAbstainUsesDefaultSteps(t *testing.T) {
	svc := newCoverageService(t, "fallback", tierChPaid("ch-paid", 5))
	if err := svc.SaveModelCombo(tieredCombo()); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	_, steps, err := r.ResolveChatPlan("tiered-combo", "chat", &IntentContext{Complexity: "", SessionKey: "sess-x"})
	if err != nil || len(steps) == 0 || steps[0].UpstreamModel != "mid-model" {
		t.Fatalf("abstain: steps=%v err=%v, want default mid-model", steps, err)
	}
}

func TestTieredComboMissingTierFallsUpward(t *testing.T) {
	combo := tieredCombo()
	delete(combo.Tiers, "simple")
	svc := newCoverageService(t, "fallback", tierChPaid("ch-paid", 5))
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	_, steps, err := r.ResolveChatPlan("tiered-combo", "chat", &IntentContext{Complexity: "simple", SessionKey: "s"})
	if err != nil || len(steps) == 0 || steps[0].UpstreamModel != "mid-model" {
		t.Fatalf("missing simple tier: steps=%v err=%v, want medium chain", steps, err)
	}
}

func TestStepPolicyFreeFirstAndChannelCost(t *testing.T) {
	svc := newCoverageService(t, "fallback", tierChFree(), tierChPaid("ch-cheap", 1), tierChPaid("ch-expensive", 9))
	combo := config.ModelCombo{
		Name: "policy-combo", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{{
			Model: "flash-model", SelectionPolicy: "cost",
			Providers: []config.CandidateProvider{
				{ChannelID: "ch-expensive"}, {ChannelID: "ch-free"}, {ChannelID: "ch-cheap"},
			},
		}},
	}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	_, steps, err := r.ResolveChatPlan("policy-combo", "chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 {
		t.Fatalf("steps = %d, want 3", len(steps))
	}
	got := []string{steps[0].Channel.ChannelID, steps[1].Channel.ChannelID, steps[2].Channel.ChannelID}
	want := []string{"ch-free", "ch-cheap", "ch-expensive"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v (free first, then cheaper channel)", got, want)
		}
	}
}

func TestModelOnlyStepWithPolicyFansOut(t *testing.T) {
	svc := newCoverageService(t, "fallback", tierChPaid("ch-expensive", 9), tierChPaid("ch-cheap", 1))
	combo := config.ModelCombo{
		Name: "fanout-combo", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{{Model: "flash-model", SelectionPolicy: "cost"}},
	}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	_, steps, err := r.ResolveChatPlan("fanout-combo", "chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].Channel.ChannelID != "ch-cheap" {
		t.Fatalf("steps = %v, want both channels cheapest first", steps)
	}

	// Without a policy the historical single-channel behavior is kept.
	combo2 := config.ModelCombo{
		Name: "single-combo", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{{Model: "flash-model"}},
	}
	if err := svc.SaveModelCombo(combo2); err != nil {
		t.Fatal(err)
	}
	_, steps, err = r.ResolveChatPlan("single-combo", "chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Fatalf("model-only step without policy expanded to %d steps, want 1", len(steps))
	}
}
