package routing

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// newCoverageService builds an isolated config.Service (persisted to a temp dir) and writes the given channels into it.
func newCoverageService(t *testing.T, strategy string, channels ...config.Channel) *config.Service {
	t.Helper()
	svc := config.NewServiceWithPath(config.AppConfig{RoutingStrategy: strategy}, filepath.Join(t.TempDir(), "config.json"))
	for _, ch := range channels {
		if _, err := svc.SaveCustomChannel(ch); err != nil {
			t.Fatalf("SaveCustomChannel(%s): %v", ch.ChannelID, err)
		}
	}
	return svc
}

func covChA() config.Channel {
	return config.Channel{
		ChannelID: "ch-a", ProviderType: "openai", ChannelType: "custom", DisplayName: "A",
		BaseURL: "https://a.test", Enabled: true, HealthStatus: "healthy",
		Models: []string{"gpt-4o", "claude-3.5-sonnet"},
	}
}

func covChB() config.Channel {
	return config.Channel{
		ChannelID: "ch-b", ProviderType: "deepseek", ChannelType: "platform", DisplayName: "B",
		BaseURL: "https://b.test", Enabled: true,
		Models: []string{"gpt-4o"},
	}
}

// ---------------------------------------------------------------------------
// Session API
// ---------------------------------------------------------------------------

func TestGetSessionKey(t *testing.T) {
	r := &Resolver{}

	// String content
	k := r.GetSessionKey([]map[string]any{{"role": "system", "content": "sys"}, {"role": "user", "content": "hello"}})
	if k == "" {
		t.Fatal("user string content should yield a session key")
	}
	// Identical content -> identical key
	if again := r.GetSessionKey([]map[string]any{{"role": "user", "content": "hello"}}); again != k {
		t.Fatalf("session key not deterministic: %q vs %q", k, again)
	}

	// Multimodal array content, first block is text
	arrKey := r.GetSessionKey([]map[string]any{{
		"role": "user",
		"content": []any{
			map[string]any{"type": "text", "text": "vision prompt"},
		},
	}})
	if arrKey == "" {
		t.Fatal("array content with text block should yield a key")
	}

	// No user message
	if got := r.GetSessionKey([]map[string]any{{"role": "assistant", "content": "x"}}); got != "" {
		t.Fatalf("no user message should yield empty key, got %q", got)
	}

	// User content empty and array empty -> break, return empty
	if got := r.GetSessionKey([]map[string]any{{"role": "user", "content": []any{}}}); got != "" {
		t.Fatalf("empty content should yield empty key, got %q", got)
	}
}

func TestSessionStepRecordGet(t *testing.T) {
	r := NewResolver(nil)

	// Empty key returns directly
	r.RecordSessionStep("", PlanStep{})
	if _, ok := r.GetSessionStep(""); ok {
		t.Fatal("empty session key must not resolve")
	}

	step := PlanStep{Channel: config.Channel{ChannelID: "ch-x"}, UpstreamModel: "m"}
	r.RecordSessionStep("sess-1", step)
	got, ok := r.GetSessionStep("sess-1")
	if !ok || got.Channel.ChannelID != "ch-x" {
		t.Fatalf("recorded session step not returned: ok=%v got=%+v", ok, got)
	}

	// Unknown key
	if _, ok := r.GetSessionStep("missing"); ok {
		t.Fatal("unknown session key must not resolve")
	}

	// Expired entry: inject directly
	r.mu.Lock()
	r.sessions["expired"] = sessionEntry{Step: step, ExpiresAt: time.Now().Add(-time.Minute)}
	r.mu.Unlock()
	if _, ok := r.GetSessionStep("expired"); ok {
		t.Fatal("expired session must not resolve")
	}
	r.mu.Lock()
	_, stillThere := r.sessions["expired"]
	r.mu.Unlock()
	if stillThere {
		t.Fatal("expired session should be evicted")
	}
}

func TestReorderBySession(t *testing.T) {
	r := NewResolver(nil)

	cands := []PlanStep{
		{Channel: config.Channel{ChannelID: "a"}, UpstreamModel: "m"},
		{Channel: config.Channel{ChannelID: "b"}, UpstreamModel: "m"},
		{Channel: config.Channel{ChannelID: "c"}, UpstreamModel: "m"},
	}

	// Empty key
	if got := r.ReorderBySession(cands, ""); len(got) != 3 || got[0].Channel.ChannelID != "a" {
		t.Fatal("empty key should pass through")
	}
	// Single element
	if got := r.ReorderBySession(cands[:1], "s"); len(got) != 1 {
		t.Fatal("single candidate should pass through")
	}
	// No session record
	if got := r.ReorderBySession(cands, "no-session"); got[0].Channel.ChannelID != "a" {
		t.Fatal("no session should pass through")
	}

	// Session record points to the 3rd candidate -> move forward
	r.RecordSessionStep("s", cands[2])
	got := r.ReorderBySession(cands, "s")
	if got[0].Channel.ChannelID != "c" || len(got) != 3 {
		t.Fatalf("session-preferred candidate should move first, got %v", got)
	}

	// Session record points to the 1st candidate -> preferredIdx == 0, keep the order
	r.RecordSessionStep("s0", cands[0])
	got = r.ReorderBySession(cands, "s0")
	if got[0].Channel.ChannelID != "a" {
		t.Fatal("preferred at index 0 should keep order")
	}
}

// ---------------------------------------------------------------------------
// cleanupLoop / expiry cleanup
// ---------------------------------------------------------------------------

func TestCleanupLoopEvictsExpired(t *testing.T) {
	old := cleanupInterval
	cleanupInterval = 2 * time.Millisecond
	t.Cleanup(func() { cleanupInterval = old })

	r := &Resolver{sessions: map[string]sessionEntry{
		"expired": {ExpiresAt: time.Now().Add(-time.Second)},
		"active":  {ExpiresAt: time.Now().Add(time.Hour)},
	}}
	go r.cleanupLoop()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		_, hasExpired := r.sessions["expired"]
		_, hasActive := r.sessions["active"]
		r.mu.Unlock()
		if !hasExpired && hasActive {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("cleanupLoop did not evict the expired session")
}

// ---------------------------------------------------------------------------
// ResolveChatPlan: non-combo path
// ---------------------------------------------------------------------------

func TestResolveChatPlanNonComboStrategies(t *testing.T) {
	for _, strategy := range []string{"fallback", "round_robin", "weighted_round_robin", "fill_first", "priority"} {
		t.Run(strategy, func(t *testing.T) {
			svc := newCoverageService(t, strategy, covChA(), covChB())
			r := NewResolver(svc)

			name, steps, err := r.ResolveChatPlan("gpt-4o", "chat", nil)
			if err != nil {
				t.Fatalf("ResolveChatPlan: %v", err)
			}
			if name != "gpt-4o" {
				t.Fatalf("name = %q, want gpt-4o", name)
			}
			if len(steps) != 2 {
				t.Fatalf("steps = %d, want 2", len(steps))
			}
		})
	}
}

func TestResolveChatPlanSingleCandidateStrategies(t *testing.T) {
	// Only one channel serves this model -> every strategy takes the len(steps)<=1 early-return branch
	for _, strategy := range []string{"round_robin", "weighted_round_robin", "fill_first", "priority"} {
		svc := newCoverageService(t, strategy, covChA(), covChB())
		r := NewResolver(svc)
		_, steps, err := r.ResolveChatPlan("claude-3.5-sonnet", "chat", nil)
		if err != nil {
			t.Fatalf("%s: %v", strategy, err)
		}
		if len(steps) != 1 {
			t.Fatalf("%s: steps = %d, want 1", strategy, len(steps))
		}
	}
}

func TestResolveChatPlanErrors(t *testing.T) {
	// No channels at all: model empty -> "no enabled channel configured"
	svc := newCoverageService(t, "fallback")
	r := NewResolver(svc)
	if _, _, err := r.ResolveChatPlan("", "chat", nil); err == nil {
		t.Fatal("empty model with no channels must error")
	}
	// Channels exist but none match: normalizedModel non-empty -> "no enabled channel can serve model"
	if _, _, err := r.ResolveChatPlan("unknown-model", "chat", nil); err == nil {
		t.Fatal("unknown model must error")
	}
}

func TestResolveChatPlanEmptyStrategyDefaults(t *testing.T) {
	svc := newCoverageService(t, "" /* strategy empty → fallback */, covChA(), covChB())
	r := NewResolver(svc)
	_, steps, err := r.ResolveChatPlan("gpt-4o", "chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(steps))
	}
}

func TestRotateSteps(t *testing.T) {
	steps := []PlanStep{
		{Channel: config.Channel{ChannelID: "a"}, UpstreamModel: "a"},
		{Channel: config.Channel{ChannelID: "b"}, UpstreamModel: "b"},
		{Channel: config.Channel{ChannelID: "c"}, UpstreamModel: "c"},
	}
	r := &Resolver{state: map[string]rotationState{}}

	// stickyLimit<=0 -> default 1; empty key -> "__default__"
	first := r.rotateSteps("", steps, 0)
	if first[0].Channel.ChannelID != "a" {
		t.Fatalf("first rotation = %s, want a", first[0].Channel.ChannelID)
	}
	second := r.rotateSteps("", steps, 0)
	if second[0].Channel.ChannelID != "b" {
		t.Fatalf("second rotation = %s, want b", second[0].Channel.ChannelID)
	}
	third := r.rotateSteps("m", steps, 2)
	if third[0].Channel.ChannelID != "a" {
		t.Fatalf("sticky=2 first call = %s, want a", third[0].Channel.ChannelID)
	}
	fourth := r.rotateSteps("m", steps, 2)
	if fourth[0].Channel.ChannelID != "a" {
		t.Fatalf("sticky=2 second call = %s, want a (still sticky)", fourth[0].Channel.ChannelID)
	}
	fifth := r.rotateSteps("m", steps, 2)
	if fifth[0].Channel.ChannelID != "b" {
		t.Fatalf("sticky=2 third call = %s, want b", fifth[0].Channel.ChannelID)
	}
}

// ---------------------------------------------------------------------------
// ResolveChatPlan: combo path / step expansion
// ---------------------------------------------------------------------------

func TestResolveChatPlanComboStrategies(t *testing.T) {
	for _, strategy := range []string{"round_robin", "weighted_round_robin", "fill_first", "priority"} {
		t.Run(strategy, func(t *testing.T) {
			svc := newCoverageService(t, "fallback", covChA(), covChB())
			if err := svc.SaveModelCombo(config.ModelCombo{
				Name: "combo-" + strategy, Strategy: strategy, StickyUses: 1,
				Steps: []config.ModelComboStep{{Model: "gpt-4o"}, {Model: "claude-3.5-sonnet"}},
			}); err != nil {
				t.Fatal(err)
			}
			r := NewResolver(svc)
			_, steps, err := r.ResolveChatPlan("combo-"+strategy, "chat", nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(steps) != 2 {
				t.Fatalf("steps = %d, want 2", len(steps))
			}
		})
	}
}

func TestResolveChatPlanComboEmptyStrategyUsesConfig(t *testing.T) {
	svc := newCoverageService(t, "round_robin", covChA(), covChB())
	// combo.Strategy left empty -> falls back to config.RoutingStrategy
	if err := svc.SaveModelCombo(config.ModelCombo{
		Name: "combo-fallback-strategy", StickyUses: 1,
		Steps: []config.ModelComboStep{{Model: "gpt-4o"}, {Model: "claude-3.5-sonnet"}},
	}); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	if _, _, err := r.ResolveChatPlan("combo-fallback-strategy", "chat", nil); err != nil {
		t.Fatal(err)
	}
}

func TestResolveChatPlanComboNoRoutes(t *testing.T) {
	// No available channels -> combo resolves empty -> error
	svc := newCoverageService(t, "fallback")
	if err := svc.SaveModelCombo(config.ModelCombo{
		Name: "combo-empty", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{{Model: "gpt-4o", ChannelID: "missing"}},
	}); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	if _, _, err := r.ResolveChatPlan("combo-empty", "chat", nil); err == nil {
		t.Fatal("combo without available routes must error")
	}
}

func TestResolveChatPlanComboExpansion(t *testing.T) {
	svc := newCoverageService(t, "fallback", covChA(), covChB())
	combo := config.ModelCombo{
		Name: "combo-expand", Strategy: "fallback", StickyUses: 1,
		Steps: []config.ModelComboStep{
			// providers[]: includes priority sorting, model fallback, and missing provider
			// Note: SaveModelCombo deduplicates by ChannelID::Model, so give each step a unique ChannelID to keep all steps.
			{
				ChannelID: "s0", Model: "gpt-4o", StepRole: "primary",
				Providers: []config.CandidateProvider{
					{ChannelID: "ch-b", Model: "gpt-4o", Priority: 5},
					{ChannelID: "ch-a", Model: "", Priority: 1},
					{ChannelID: "gone", Model: "gpt-4o", Priority: 2},
				},
			},
			// channels[] (intermediate steps, role defaults to backup)
			{ChannelID: "s1", Model: "claude-3.5-sonnet", Channels: []string{"ch-a", "gone"}},
			// providers[] all missing + cross-provider fallback
			{ChannelID: "s2", Model: "gpt-4o", Providers: []config.CandidateProvider{{ChannelID: "gone"}}, AllowCrossProviderFallback: true},
			// channels[] all missing + cross-provider fallback
			{ChannelID: "s3", Model: "gpt-4o", Channels: []string{"gone"}, AllowCrossProviderFallback: true},
			// No providers/channels -> single-channel fallback
			{ChannelID: "s4", Model: "gpt-4o"},
		},
	}
	if err := svc.SaveModelCombo(combo); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(svc)
	name, steps, err := r.ResolveChatPlan("combo-expand", "chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	if name != "combo-expand" {
		t.Fatalf("name = %q", name)
	}
	if len(steps) < 6 {
		t.Fatalf("expanded steps = %d, want >= 6", len(steps))
	}
}

func TestTryCrossProviderFallback(t *testing.T) {
	svc := newCoverageService(t, "fallback", covChA(), covChB())
	r := NewResolver(svc)

	// Empty model
	if got := r.tryCrossProviderFallback(""); got != nil {
		t.Fatal("empty model should return nil")
	}
	// Has a match
	if got := r.tryCrossProviderFallback("gpt-4o"); len(got) == 0 {
		t.Fatal("resolvable model should return candidates")
	}
	// No match
	if got := r.tryCrossProviderFallback("no-such-model"); got != nil {
		t.Fatal("unresolvable model should return nil")
	}
}

func TestExpandStepCandidatesDisabledChannel(t *testing.T) {
	disabled := config.Channel{ChannelID: "ch-off", ProviderType: "openai", ChannelType: "custom",
		BaseURL: "https://off.test", Enabled: false, Models: []string{"gpt-4o"}}
	svc := newCoverageService(t, "fallback", covChA(), disabled)
	r := NewResolver(svc)

	// providers points to a disabled channel -> skipped -> only cross-provider fallback remains (AllowCrossProviderFallback=false -> empty)
	cands := r.expandStepCandidates(config.ModelComboStep{
		Model:     "gpt-4o",
		Providers: []config.CandidateProvider{{ChannelID: "ch-off"}},
	})
	if len(cands) != 0 {
		t.Fatalf("disabled provider should be skipped, got %d", len(cands))
	}
}

// ---------------------------------------------------------------------------
// Selection strategy ordering / scoring
// ---------------------------------------------------------------------------

func TestSortCandidatesByPolicy(t *testing.T) {
	r := &Resolver{}
	cands := []expandedCandidate{
		{channel: config.Channel{ChannelID: "a", HealthStatus: "down", ChannelType: "custom"}, model: "gpt-4o"},
		{channel: config.Channel{ChannelID: "b", HealthStatus: "healthy", ChannelType: "platform"}, model: "gpt-4o-mini"},
		{channel: config.Channel{ChannelID: "c", HealthStatus: "unknown", ChannelType: "custom"}, model: "claude-3-opus"},
	}

	for _, policy := range []string{"stability", "cost", "latency", "throughput", "unknown-policy"} {
		got := r.sortCandidatesByPolicy(cands, policy)
		if len(got) != len(cands) {
			t.Fatalf("policy %q changed length: %d", policy, len(got))
		}
	}
	// Single element / empty strategy passes through
	if got := r.sortCandidatesByPolicy(cands[:1], "cost"); len(got) != 1 {
		t.Fatal("single candidate should pass through")
	}
	if got := r.sortCandidatesByPolicy(cands, ""); len(got) != 3 {
		t.Fatal("empty policy should pass through")
	}

	// stable: healthy first
	got := r.sortCandidatesByPolicy(cands, "stability")
	if got[0].channel.ChannelID != "b" {
		t.Fatalf("stability: first = %s, want b", got[0].channel.ChannelID)
	}
	// throughput: platform first
	got = r.sortCandidatesByPolicy(cands, "throughput")
	if got[0].channel.ChannelID != "b" {
		t.Fatalf("throughput: first = %s, want b", got[0].channel.ChannelID)
	}
}

func TestHealthAndThroughputScore(t *testing.T) {
	if healthScore("healthy") != 2 || healthScore("unknown") != 1 || healthScore("down") != 0 {
		t.Fatal("healthScore mapping wrong")
	}
	if throughputScore("platform") != 2 || throughputScore("custom") != 1 {
		t.Fatal("throughputScore mapping wrong")
	}
}

func TestCandidateLatencyMsFallback(t *testing.T) {
	// No P95 sample -> fall back to the heuristic estimate
	got := candidateLatencyMs(expandedCandidate{
		channel: config.Channel{ChannelID: "cov-lat-none", ChannelType: "platform"},
		model:   "gpt-4o",
	})
	if got <= 0 {
		t.Fatalf("latency = %v, want > 0", got)
	}
}

// ---------------------------------------------------------------------------
// lookup / grant / single channel
// ---------------------------------------------------------------------------

func TestLookupChannelAndMarketGrant(t *testing.T) {
	svc := newCoverageService(t, "fallback", covChA())
	r := &Resolver{configSvc: svc}

	if ch, ok := r.lookupChannel("ch-a"); !ok || ch.ChannelID != "ch-a" {
		t.Fatal("configured channel should resolve")
	}
	if _, ok := r.lookupChannel("missing"); ok {
		t.Fatal("unknown channel should not resolve")
	}

	ch, ok := r.lookupChannel("grant://g1")
	if !ok {
		t.Fatal("market grant channel should resolve")
	}
	if ch.ChannelType != "market_grant" || ch.ProviderType != "market_grant" || !ch.Enabled {
		t.Fatalf("unexpected grant channel: %+v", ch)
	}
}

func TestAppendSingleChannelStep(t *testing.T) {
	svc := newCoverageService(t, "fallback", covChA())
	r := &Resolver{configSvc: svc}

	// Explicit ChannelID is valid and enabled
	var steps []PlanStep
	if !r.appendSingleChannelStep(&steps, config.ModelComboStep{ChannelID: "ch-a", Model: "gpt-4o"}, "primary") {
		t.Fatal("enabled channel id should append")
	}
	// ChannelID invalid, but the model can be resolved
	if !r.appendSingleChannelStep(&steps, config.ModelComboStep{ChannelID: "missing", Model: "gpt-4o"}, "backup") {
		t.Fatal("fallback via model resolution should append")
	}
	// Both fail
	if r.appendSingleChannelStep(&steps, config.ModelComboStep{Model: "no-such"}, "backup") {
		t.Fatal("unresolvable step must not append")
	}
}

// ---------------------------------------------------------------------------
// Constraints and numeric helpers
// ---------------------------------------------------------------------------

func TestToFloat64(t *testing.T) {
	cases := []struct {
		in   any
		want float64
		ok   bool
	}{
		{float64(1.5), 1.5, true},
		{int(3), 3, true},
		{int64(4), 4, true},
		{json.Number("2.5"), 2.5, true},
		{json.Number("bad"), 0, false},
		{"string", 0, false},
		{nil, 0, false},
	}
	for _, tc := range cases {
		got, ok := toFloat64(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("toFloat64(%v) = (%v,%v), want (%v,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestEstimateChannelLatencyMsDefault(t *testing.T) {
	if got := estimateChannelLatencyMs("custom"); got != 500 {
		t.Fatalf("custom = %v, want 500", got)
	}
	if got := estimateChannelLatencyMs("platform"); got != 1500 {
		t.Fatalf("platform = %v, want 1500", got)
	}
	if got := estimateChannelLatencyMs("weird"); got != 1000 {
		t.Fatalf("default = %v, want 1000", got)
	}
}

func TestEstimatePlanStepLatencyMsUsesMeasuredP95(t *testing.T) {
	RecordLatency("cov-lat-ch", 1234)
	got := estimatePlanStepLatencyMs(PlanStep{Channel: config.Channel{ChannelID: "cov-lat-ch"}})
	if got != 1234 {
		t.Fatalf("latency = %v, want measured P95 1234", got)
	}
}

func TestSortByTaskType(t *testing.T) {
	steps := []PlanStep{
		{Channel: config.Channel{ChannelID: "other", ProviderType: "mistral", ChannelType: "custom"}, UpstreamModel: "m1"},
		{Channel: config.Channel{ChannelID: "openai", ProviderType: "openai", ChannelType: "platform"}, UpstreamModel: "m2"},
		{Channel: config.Channel{ChannelID: "google", ProviderType: "google", ChannelType: "platform"}, UpstreamModel: "m3"},
	}
	r := &Resolver{}

	// Threshold: <=1 or empty/chat passes through
	if got := r.sortByTaskType(steps, "chat"); got[0].Channel.ChannelID != "other" {
		t.Fatal("chat should pass through")
	}
	if got := r.sortByTaskType(steps[:1], "tools"); got[0].Channel.ChannelID != "other" {
		t.Fatal("single should pass through")
	}
	if got := r.sortByTaskType(steps, ""); got[0].Channel.ChannelID != "other" {
		t.Fatal("empty taskType should pass through")
	}

	// tools: openai/google first
	got := r.sortByTaskType(steps, "tools")
	if got[0].Channel.ProviderType != "openai" {
		t.Fatalf("tools: first = %s, want openai", got[0].Channel.ProviderType)
	}
	// json
	got = r.sortByTaskType(steps, "json")
	if got[0].Channel.ProviderType != "openai" {
		t.Fatalf("json: first = %s, want openai", got[0].Channel.ProviderType)
	}
	// structured_output shares the json branch
	_ = r.sortByTaskType(steps, "structured_output")
	// long_context: platform first
	got = r.sortByTaskType(steps, "long_context")
	if got[0].Channel.ChannelType != "platform" {
		t.Fatalf("long_context: first = %s, want platform", got[0].Channel.ChannelType)
	}
	// batch_low_cost
	got = r.sortByTaskType(steps, "batch_low_cost")
	if got[0].Channel.ProviderType != "google" {
		t.Fatalf("batch_low_cost: first = %s, want google", got[0].Channel.ProviderType)
	}
	// Unknown taskType passes through
	if got := r.sortByTaskType(steps, "weird"); got[0].Channel.ChannelID != "other" {
		t.Fatal("unknown taskType should pass through")
	}
}

func TestCalculateIntentFitScoreTags(t *testing.T) {
	r := &Resolver{}
	// react tag + claude -> +20
	if got := r.calculateIntentFitScore(PlanStep{UpstreamModel: "claude-3.5-sonnet"},
		&IntentContext{Scenario: "casual", Tags: []string{"react"}}, ""); got != 120 {
		t.Fatalf("react score = %v, want 120", got)
	}
	// svg tag + stable-diffusion -> +25
	if got := r.calculateIntentFitScore(PlanStep{UpstreamModel: "stable-diffusion-xl"},
		&IntentContext{Scenario: "casual", Tags: []string{"svg"}}, ""); got != 125 {
		t.Fatalf("svg score = %v, want 125", got)
	}
	// math tag + reasoner -> +30
	if got := r.calculateIntentFitScore(PlanStep{UpstreamModel: "deepseek-reasoner"},
		&IntentContext{Scenario: "casual", Tags: []string{"math"}}, ""); got != 130 {
		t.Fatalf("math score = %v, want 130", got)
	}
}

// ---------------------------------------------------------------------------
// fillFirstState / priority buckets
// ---------------------------------------------------------------------------

func TestFillFirstReorder(t *testing.T) {
	f := newFillFirstState()

	// Single element passes through
	if got := f.reorder("k", prioSteps([2]any{"a", 1})); len(got) != 1 {
		t.Fatal("single candidate should pass through")
	}

	steps := []PlanStep{
		{Channel: config.Channel{ChannelID: "d", Priority: 0}, UpstreamModel: "d"}, // default priority
		{Channel: config.Channel{ChannelID: "a", Priority: 1}, UpstreamModel: "a"},
		{Channel: config.Channel{ChannelID: "b", Priority: 2}, UpstreamModel: "b"},
	}

	// No active -> set to the highest-priority a, and a is already first -> return directly
	got := f.reorder("k", steps)
	if got[0].Channel.ChannelID != "a" {
		t.Fatalf("first reorder should put highest priority first, got %s", got[0].Channel.ChannelID)
	}

	// Switch to the next active=b; after reordering b is first
	f.advanceActive("k", steps)
	got = f.reorder("k", steps)
	if got[0].Channel.ChannelID != "b" {
		t.Fatalf("active channel should move to front, got %s", got[0].Channel.ChannelID)
	}

	// active not in candidates -> reset to the first
	f.mu.Lock()
	f.active["k"] = "zzz"
	f.mu.Unlock()
	got = f.reorder("k", steps)
	if got[0].Channel.ChannelID != "a" {
		t.Fatalf("stale active should reset to first, got %s", got[0].Channel.ChannelID)
	}
}

func TestAdvanceActive(t *testing.T) {
	f := newFillFirstState()
	steps := prioSteps([2]any{"a", 1}, [2]any{"b", 2})

	// Empty candidates -> delete
	f.advanceActive("k", nil)
	f.mu.Lock()
	_, ok := f.active["k"]
	f.mu.Unlock()
	if ok {
		t.Fatal("advanceActive with no candidates should delete the active entry")
	}

	// No active -> set to the first
	f.advanceActive("k", steps)
	f.mu.Lock()
	active := f.active["k"]
	f.mu.Unlock()
	if active != "a" {
		t.Fatalf("active = %s, want a", active)
	}

	// active exists -> advance to the next
	f.advanceActive("k", steps)
	f.mu.Lock()
	active = f.active["k"]
	f.mu.Unlock()
	if active != "b" {
		t.Fatalf("active = %s, want b", active)
	}

	// active not in candidates -> reset to the first
	f.mu.Lock()
	f.active["k"] = "zzz"
	f.mu.Unlock()
	f.advanceActive("k", steps)
	f.mu.Lock()
	active = f.active["k"]
	f.mu.Unlock()
	if active != "a" {
		t.Fatalf("active = %s, want a after reset", active)
	}
}

func TestReorderWithPriorityBucketsBranches(t *testing.T) {
	r := &Resolver{}

	// len<=1 passes through
	if got := r.reorderWithPriorityBuckets("k", prioSteps([2]any{"a", 1}), nil); len(got) != 1 {
		t.Fatal("single candidate should pass through")
	}

	// All same priority + nil wrrState -> pass through
	same := prioSteps([2]any{"a", 1}, [2]any{"b", 1})
	if got := r.reorderWithPriorityBuckets("k", same, nil); len(got) != 2 {
		t.Fatal("same-priority with nil wrr should pass through")
	}

	// Multiple buckets + multiple elements per bucket -> intra-bucket WRR
	multi := prioSteps([2]any{"p1a", 1}, [2]any{"p1b", 1}, [2]any{"p2", 2})
	wrr := newSmoothWRRState()
	got := r.reorderWithPriorityBuckets("k", multi, wrr)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
}

// ---------------------------------------------------------------------------
// Latency tracker
// ---------------------------------------------------------------------------

func TestGetAvgLatencyGlobal(t *testing.T) {
	RecordLatency("cov-avg-ch", 10)
	RecordLatency("cov-avg-ch", 30)
	if got := GetAvgLatency("cov-avg-ch"); got != 20 {
		t.Fatalf("avg = %v, want 20", got)
	}
	if got := GetAvgLatency("cov-avg-missing"); got != 0 {
		t.Fatalf("avg of unknown = %v, want 0", got)
	}
}

func TestSortFloat64sUnsorted(t *testing.T) {
	vals := []float64{5, 2, 9, 1, 7}
	sortFloat64s(vals)
	for i := 1; i < len(vals); i++ {
		if vals[i-1] > vals[i] {
			t.Fatalf("not sorted: %v", vals)
		}
	}
}

// ---------------------------------------------------------------------------
// weighted_rr weight fallback
// ---------------------------------------------------------------------------

func TestWRRZeroWeightFallsBackTo1(t *testing.T) {
	s := newSmoothWRRState()
	steps := []PlanStep{
		{Channel: config.Channel{ChannelID: "a", Weight: 0}, UpstreamModel: "a"},
		{Channel: config.Channel{ChannelID: "b", Weight: 0}, UpstreamModel: "b"},
	}
	s.initGroup("g", steps) // rebuild path: w<=0 -> 1
	s.initGroup("g", steps) // update path: w<=0 -> 1
	s.mu.Lock()
	w := s.items["g"][0].weight
	s.mu.Unlock()
	if w != 1 {
		t.Fatalf("zero weight should coerce to 1, got %d", w)
	}
}

// ---------------------------------------------------------------------------
// task_detect all task-type branches
// ---------------------------------------------------------------------------

func TestDetectTaskTypeBranches(t *testing.T) {
	msg := func(content string) []map[string]any {
		return []map[string]any{{"role": "user", "content": content}}
	}

	if got := DetectTaskType(nil); got != "chat" {
		t.Fatalf("empty messages = %q, want chat", got)
	}
	if got := DetectTaskType(msg(`here is a "tools" block`)); got != "tools" {
		t.Fatalf("tools literal = %q, want tools", got)
	}
	if got := DetectTaskType(msg("return json with schema")); got != "json" {
		t.Fatalf("json schema = %q, want json", got)
	}
	if got := DetectTaskType(msg("provide structured output please")); got != "json" {
		t.Fatalf("structured output = %q, want json", got)
	}
	if got := DetectTaskType(msg(strings.Repeat("x", 8500))); got != "long_context" {
		t.Fatalf("long content = %q, want long_context", got)
	}
	if got := DetectTaskType(msg("classify these rows in bulk")); got != "batch_low_cost" {
		t.Fatalf("batch = %q, want batch_low_cost", got)
	}
	if got := DetectTaskType(msg("hello there")); got != "chat" {
		t.Fatalf("plain = %q, want chat", got)
	}
}

// ---------------------------------------------------------------------------
// auto_scorer boundary branches
// ---------------------------------------------------------------------------

func TestScoreFactorBoundaries(t *testing.T) {
	s := NewScorer(AutoDefault)

	// health=false -> 0 (call directly to bypass Score's early return)
	if got := s.scoreFactor(FactorHealth, RuntimeStats{Healthy: false}); got != 0 {
		t.Fatalf("health(false) = %v, want 0", got)
	}
	// cost boundary
	if got := s.scoreFactor(FactorCost, RuntimeStats{CostPer1M: 0}); got != 50 {
		t.Fatalf("cost(0) = %v, want 50", got)
	}
	if got := s.scoreFactor(FactorCost, RuntimeStats{CostPer1M: 25}); got != 0 {
		t.Fatalf("cost(25) = %v, want 0", got)
	}
	// latency boundary
	if got := s.scoreFactor(FactorLatency, RuntimeStats{LatencyMs: 0}); got != 50 {
		t.Fatalf("latency(0) = %v, want 50", got)
	}
	if got := s.scoreFactor(FactorLatency, RuntimeStats{LatencyMs: 20000}); got != 0 {
		t.Fatalf("latency(20000) = %v, want 0", got)
	}
	// freshness boundary
	if got := s.scoreFactor(FactorFreshness, RuntimeStats{LastUsedMs: 0}); got != 100 {
		t.Fatalf("freshness(0) = %v, want 100", got)
	}
	if got := s.scoreFactor(FactorFreshness, RuntimeStats{LastUsedMs: 9999999}); got != 0 {
		t.Fatalf("freshness(huge) = %v, want 0", got)
	}
	// throughput boundary
	if got := s.scoreFactor(FactorThroughput, RuntimeStats{ThroughputRPM: 0}); got != 50 {
		t.Fatalf("throughput(0) = %v, want 50", got)
	}
	if got := s.scoreFactor(FactorThroughput, RuntimeStats{ThroughputRPM: 200}); got != 100 {
		t.Fatalf("throughput(200) = %v, want 100", got)
	}
	// context window boundary
	if got := s.scoreFactor(FactorContextWindow, RuntimeStats{ContextWindow: 0}); got != 50 {
		t.Fatalf("ctx(0) = %v, want 50", got)
	}
	if got := s.scoreFactor(FactorContextWindow, RuntimeStats{ContextWindow: 300000}); got != 100 {
		t.Fatalf("ctx(300000) = %v, want 100", got)
	}
	// availability=false
	if got := s.scoreFactor(FactorAvailability, RuntimeStats{Available: false}); got != 0 {
		t.Fatalf("availability(false) = %v, want 0", got)
	}
	// Unknown factor defaults to 50
	if got := s.scoreFactor(ScoringFactor("weird"), RuntimeStats{}); got != 50 {
		t.Fatalf("unknown factor = %v, want 50", got)
	}
}

func TestDefaultWeightsVariants(t *testing.T) {
	for _, v := range []AutoVariant{AutoDefault, AutoCoding, AutoFast, AutoCheap, AutoOffline, AutoSmart} {
		w := defaultWeights(v)
		if len(w) == 0 {
			t.Fatalf("variant %q returned empty weights", v)
		}
	}
}

// ---------------------------------------------------------------------------
// cost_optimized
// ---------------------------------------------------------------------------

func TestCostOptimizedTokenDefaults(t *testing.T) {
	s := NewCostOptimizedStrategy(0, 0) // triggers default token estimation
	if s.estimatedInputTokens != 1000 || s.estimatedOutputTokens != 500 {
		t.Fatalf("defaults = (%d,%d), want (1000,500)", s.estimatedInputTokens, s.estimatedOutputTokens)
	}
}

func TestCostOptimizedPricedBeforeUnpriced(t *testing.T) {
	// Order is [priced, unpriced] -> the sort comparator hits the "i unpriced & j priced" branch
	candidates := []CostCandidate{
		{Model: "cheap", ChannelID: "ch-priced", InputPricePer1M: 1, OutputPricePer1M: 1, HasPricing: true},
		{Model: "unknown", ChannelID: "ch-unpriced", HasPricing: false},
	}
	s := NewCostOptimizedStrategy(1000, 500)
	selected, err := s.Select(candidates)
	if err != nil {
		t.Fatal(err)
	}
	if selected.ChannelID != "ch-priced" {
		t.Fatalf("selected = %s, want ch-priced", selected.ChannelID)
	}
}
