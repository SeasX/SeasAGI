package optimizer

import (
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"os"
	"path/filepath"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// newTestHarness builds an optimizer Service backed by real config/usage
// services that persist into temporary directories. HOME is redirected so the
// usage service never touches the developer's ~/.seasagi state.
func newTestHarness(t *testing.T, cfg config.AppConfig) (*Service, *config.Service, *usage.Service) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	// Plan computation can log through the global logger, which opens the
	// client log file under the isolated HOME; close it before TempDir
	// cleanup tries to remove that directory (the open file blocks removal
	// on Windows).
	t.Cleanup(func() { _ = logging.Close() })
	cfgSvc := config.NewServiceWithPath(cfg, filepath.Join(t.TempDir(), "config.json"))
	usageSvc := usage.NewService()
	return NewService(cfgSvc, usageSvc), cfgSvc, usageSvc
}

func findRec(recs []Recommendation, from, to string) *Recommendation {
	for i := range recs {
		if recs[i].FromModel == from && recs[i].ToModel == to {
			return &recs[i]
		}
	}
	return nil
}

func hasRecFrom(recs []Recommendation, from string) bool {
	for _, r := range recs {
		if r.FromModel == from {
			return true
		}
	}
	return false
}

// --- GetOptimizationPlan end-to-end coverage across modes and task types ---

func TestGetOptimizationPlan_AllModesAndTaskTypes(t *testing.T) {
	svc, cfgSvc, usageSvc := newTestHarness(t, config.AppConfig{})

	if _, err := cfgSvc.SaveCustomChannel(config.Channel{
		ChannelID:    "ch-1",
		ProviderType: "openai",
		DisplayName:  "Channel One",
		BaseURL:      "https://api.example.com",
	}); err != nil {
		t.Fatalf("SaveCustomChannel: %v", err)
	}

	// Two records for gpt-4o exercise aggregation accumulation.
	usageSvc.RecordUsage("ch-1", "Channel One", "gpt-4o", 1_000_000, 500_000)
	usageSvc.RecordUsage("ch-1", "Channel One", "gpt-4o", 200_000, 100_000)
	usageSvc.RecordUsage("ch-1", "Channel One", "claude-4-opus", 1_000_000, 500_000)
	usageSvc.RecordUsage("ch-1", "Channel One", "gpt-4-turbo", 1_000_000, 500_000)
	usageSvc.RecordUsage("ch-1", "Channel One", "claude-3-opus", 1_000_000, 500_000)
	usageSvc.RecordUsage("ch-1", "Channel One", "gemini-1.5-flash", 1_000_000, 500_000)
	// Model without pricing entry must be skipped (hasCurrent == false).
	usageSvc.RecordUsage("ch-1", "Channel One", "unknown-model-for-test", 1_000_000, 500_000)

	svc.SetCloudModelStats([]ModelStatsInfo{
		{Model: "gpt-4o", AvgLatencyMs: 2000, ErrorRate: 0.08},
		{Model: "claude-4-opus", AvgLatencyMs: 3000, ErrorRate: 0.02},
		{Model: "gpt-4-turbo", AvgLatencyMs: 500, ErrorRate: 0.1},
		{Model: "deepseek-v4-pro", AvgLatencyMs: 800, ErrorRate: 0.01},
		{Model: "claude-3-opus", AvgLatencyMs: 1500, ErrorRate: 0.06},
		{Model: "gemini-1.5-flash", AvgLatencyMs: 300, ErrorRate: 0.02},
		{Model: "gemini-2.0-flash", AvgLatencyMs: 200, ErrorRate: 0.01},
	})

	// Give a couple of pricing entries latency/error so scoreValue exercises
	// the latency and error deltas during auto-strategy sorting.
	svc.pricing["gpt-4-turbo"] = ModelPriceInfo{InputPricePer1M: 10, OutputPricePer1M: 30, Quality: 9, AvgLatencyMs: 500, ErrorRate: 0.1}
	svc.pricing["deepseek-v4-pro"] = ModelPriceInfo{InputPricePer1M: 0.5, OutputPricePer1M: 2, Quality: 9, AvgLatencyMs: 200, ErrorRate: 0.02}

	// Value-first (default when mode == "").
	plan := svc.GetOptimizationPlan("", "")
	if plan.Mode != ModeValueFirst {
		t.Fatalf("expected default mode %q, got %q", ModeValueFirst, plan.Mode)
	}
	if plan.TaskType != TaskGeneralChat {
		t.Fatalf("expected normalized task type %q, got %q", TaskGeneralChat, plan.TaskType)
	}
	if r := findRec(plan.Recommendations, "gpt-4-turbo", "deepseek-v4-pro"); r == nil {
		t.Fatalf("expected open-model recommendation gpt-4-turbo -> deepseek-v4-pro")
	}
	// Value mode prefers an open model when one matches on quality: since
	// glm-5.3 joined the quality table (CB-11, quality 10 = claude-3-opus,
	// input 1.4 vs opus ~15), the open branch lands on glm-5.3. Before
	// glm-5.3 was rated, this was gpt-5 (1.25/10, quality 11).
	if r := findRec(plan.Recommendations, "claude-3-opus", "glm-5.3"); r == nil {
		t.Fatalf("expected open-model recommendation claude-3-opus -> glm-5.3")
	}
	if !hasRecFrom(plan.Recommendations, "gemini-1.5-flash") {
		t.Fatalf("expected an upgrade recommendation from gemini-1.5-flash")
	}
	if hasRecFrom(plan.Recommendations, "unknown-model-for-test") {
		t.Fatalf("unpriced model must not produce recommendations")
	}
	if hasRecFrom(plan.Recommendations, "gpt-4o") {
		// gpt-4o has neither a cheaper nor a better alternative in value mode.
		t.Logf("note: gpt-4o produced a value recommendation (pricing table changed?)")
	}

	// Quality-first.
	qPlan := svc.GetOptimizationPlan(ModeQualityFirst, "")
	if qPlan.Strategy != ModeQualityFirst {
		t.Fatalf("quality plan strategy = %q", qPlan.Strategy)
	}
	// Quality-first picks a highest-rated model in the pool. Since CB-11
	// the pool includes priced catalog models with tier-proxy quality, and
	// the tier table rates the claude-fable-5 family at 13 — above
	// claude-4-opus (12), which was the winner when the pool was limited
	// to the hand-rated quality table. Family members can tie at the top
	// (fable-5 and fable-5-1 have tied on price and quality since the
	// 2026-12-10 price verification), so assert the target carries the
	// pool's max quality instead of naming one SKU.
	maxQ := 0
	for _, p := range svc.pricing {
		if p.Quality > maxQ {
			maxQ = p.Quality
		}
	}
	var qRec *Recommendation
	for i := range qPlan.Recommendations {
		if qPlan.Recommendations[i].FromModel == "gpt-4o" {
			qRec = &qPlan.Recommendations[i]
			break
		}
	}
	if qRec == nil {
		t.Fatalf("expected a quality recommendation from gpt-4o")
	}
	if got := svc.pricing[qRec.ToModel].Quality; got != maxQ {
		t.Fatalf("quality recommendation gpt-4o -> %s has quality %d, want pool max %d", qRec.ToModel, got, maxQ)
	}

	// Auto strategy, high savings => cost_optimized.
	autoPlan := svc.GetOptimizationPlan(ModeAutoStrategy, TaskLongContext)
	if autoPlan.Strategy != "cost_optimized" {
		t.Fatalf("auto strategy = %q, want cost_optimized", autoPlan.Strategy)
	}
	if autoPlan.TaskType != TaskLongContext {
		t.Fatalf("auto plan task type = %q", autoPlan.TaskType)
	}

	// Unknown mode falls through to the default savings sort.
	weirdPlan := svc.GetOptimizationPlan("weird_mode", TaskVision)
	if weirdPlan.Strategy != "weird_mode" || weirdPlan.Mode != "weird_mode" {
		t.Fatalf("unexpected weird plan: %+v", weirdPlan)
	}

	// Task-type aliases and remaining task types exercise normalize/decorate/sort.
	for _, tt := range []struct {
		mode string
		task string
		want string
	}{
		{ModeValueFirst, "tools", TaskToolCalling},
		{ModeValueFirst, "json", TaskStructured},
		{ModeValueFirst, TaskStructured, TaskStructured},
		{ModeValueFirst, TaskVision, TaskVision},
		{ModeQualityFirst, TaskToolCalling, TaskToolCalling},
	} {
		p := svc.GetOptimizationPlan(tt.mode, tt.task)
		if p.TaskType != tt.want {
			t.Errorf("GetOptimizationPlan(%q, %q).TaskType = %q, want %q", tt.mode, tt.task, p.TaskType, tt.want)
		}
	}
}

func TestGetOptimizationPlan_AutoStrategyBalanced(t *testing.T) {
	svc, _, usageSvc := newTestHarness(t, config.AppConfig{})
	// Tiny usage volume keeps the top savings below the cost_optimized threshold.
	usageSvc.RecordUsage("ch-x", "Chan X", "gpt-4-turbo", 1000, 500)
	usageSvc.RecordUsage("ch-x", "Chan X", "claude-3-opus", 1000, 500)

	plan := svc.GetOptimizationPlan(ModeAutoStrategy, "")
	if plan.Strategy != "balanced" {
		t.Fatalf("auto strategy = %q, want balanced", plan.Strategy)
	}
}

func TestGetOptimizationPlan_NoUsage(t *testing.T) {
	svc, _, _ := newTestHarness(t, config.AppConfig{})
	plan := svc.GetOptimizationPlan(ModeValueFirst, TaskGeneralChat)
	if len(plan.Recommendations) != 0 {
		t.Fatalf("expected no recommendations without usage, got %d", len(plan.Recommendations))
	}
	if plan.MonthlySavings != 0 {
		t.Fatalf("expected zero savings, got %f", plan.MonthlySavings)
	}
}

// --- aggregateModelUsage ---

func TestAggregateModelUsage(t *testing.T) {
	svc := &Service{}
	aggs := svc.aggregateModelUsage([]usage.UsageRecord{
		{Model: "m1", RequestCount: 2, InputTokens: 100, OutputTokens: 50, CostUSD: 1.5, ChannelID: "c1"},
		{Model: "m1", RequestCount: 3, InputTokens: 200, OutputTokens: 70, CostUSD: 2.5, ChannelID: "c2"},
		{Model: "m2", RequestCount: 1, InputTokens: 10, OutputTokens: 5, CostUSD: 0.1, ChannelID: "c3"},
	})
	if len(aggs) != 2 {
		t.Fatalf("expected 2 aggregates, got %d", len(aggs))
	}
	m1 := aggs["m1"]
	if m1.TotalRequests != 5 || m1.TotalInput != 300 || m1.TotalOutput != 120 || m1.TotalCost != 4.0 {
		t.Fatalf("unexpected m1 aggregate: %+v", m1)
	}
	if len(m1.ChannelIDs) != 2 {
		t.Fatalf("expected 2 channel ids, got %v", m1.ChannelIDs)
	}
}

// --- scoreValue ---

func TestScoreValue(t *testing.T) {
	svc := &Service{pricing: map[string]ModelPriceInfo{
		"src": {Quality: 7, InputPricePer1M: 4, AvgLatencyMs: 800, ErrorRate: 0.2},
		"dst": {Quality: 9, InputPricePer1M: 2, AvgLatencyMs: 400, ErrorRate: 0.1},
	}}
	got := svc.scoreValue(Recommendation{FromModel: "src", ToModel: "dst", SavingsUSD: 10})
	// savings*0.35 + qualityGap*2 + costRatio*3 + latencyDelta + errorDelta*2
	want := 10*0.35 + 2*2.0 + (4.0/2.0)*3.0 + ((800.0 - 400.0) / 100) + ((0.2 - 0.1) * 50 * 2)
	if got != want {
		t.Fatalf("scoreValue = %v, want %v", got, want)
	}

	// Missing pricing entries fall back to raw savings.
	if got := svc.scoreValue(Recommendation{FromModel: "missing", ToModel: "dst", SavingsUSD: 3}); got != 3 {
		t.Fatalf("expected savings fallback for missing src, got %v", got)
	}
	if got := svc.scoreValue(Recommendation{FromModel: "src", ToModel: "missing", SavingsUSD: 4}); got != 4 {
		t.Fatalf("expected savings fallback for missing dst, got %v", got)
	}
}

// --- findBestAlternative early return and dispatch ---

func TestFindBestAlternative_NoCandidates(t *testing.T) {
	svc := &Service{pricing: map[string]ModelPriceInfo{"solo": {Quality: 5}}}
	if rec := svc.findBestAlternative("solo", svc.pricing["solo"], &modelAggregate{}, nil, ModeValueFirst, TaskGeneralChat); rec != nil {
		t.Fatalf("expected nil when no candidates exist, got %+v", rec)
	}
}

func TestFindBestAlternative_DefaultModeDispatch(t *testing.T) {
	svc := &Service{pricing: initModelPricing()}
	// An unknown mode falls through to the value alternative implementation.
	rec := svc.findBestAlternative("gpt-4-turbo", svc.pricing["gpt-4-turbo"], &modelAggregate{}, nil, "unknown", TaskGeneralChat)
	if rec == nil || rec.FromModel != "gpt-4-turbo" {
		t.Fatalf("expected a value recommendation, got %+v", rec)
	}
}

// --- resolveChannel ---

func TestResolveChannel(t *testing.T) {
	svc := &Service{}
	channels := []config.Channel{{ChannelID: "c1", DisplayName: "First"}}

	if id, name := svc.resolveChannel(&modelAggregate{}, channels); id != "" || name != "" {
		t.Fatalf("expected empty result for no channels, got %q %q", id, name)
	}
	if id, name := svc.resolveChannel(&modelAggregate{ChannelIDs: []string{"c1"}}, channels); id != "c1" || name != "First" {
		t.Fatalf("expected c1/First, got %q %q", id, name)
	}
	if id, name := svc.resolveChannel(&modelAggregate{ChannelIDs: []string{"other"}}, channels); id != "" || name != "" {
		t.Fatalf("expected empty result for unmatched channel, got %q %q", id, name)
	}
}

// --- modelTag ---

func TestModelTag(t *testing.T) {
	cases := map[string]string{
		"gpt-4o":            "closed",
		"deepseek-chat":     "open",
		"deepseek-v4-pro":   "open",
		"gpt-4o-2024-11-20": "closed", // prefix match
		"deepseek-chat-v9":  "open",   // prefix match
		"totally-unknown":   "closed",
	}
	for model, want := range cases {
		if got := modelTag(model); got != want {
			t.Errorf("modelTag(%q) = %q, want %q", model, got, want)
		}
	}
}

// --- cloud model stats ---

func TestSetAndGetCloudModelStats(t *testing.T) {
	svc := NewService(nil, nil)
	svc.SetCloudModelStats([]ModelStatsInfo{
		{Model: "a", AvgLatencyMs: 100},
		{Model: "b", AvgLatencyMs: 200},
	})
	got := svc.GetCloudModelStats()
	if len(got) != 2 {
		t.Fatalf("expected 2 stats, got %d", len(got))
	}
	// Overwriting replaces rather than appends.
	svc.SetCloudModelStats([]ModelStatsInfo{{Model: "c"}})
	if got := svc.GetCloudModelStats(); len(got) != 1 || got[0].Model != "c" {
		t.Fatalf("expected replaced stats, got %+v", got)
	}
}

// --- formatting helpers ---

func TestHasLatencyIssue(t *testing.T) {
	if !hasLatencyIssue(ModelStatsInfo{AvgLatencyMs: 3001}) {
		t.Fatal("expected latency > 3000 to be an issue")
	}
	if !hasLatencyIssue(ModelStatsInfo{ErrorRate: 0.11}) {
		t.Fatal("expected error rate > 0.1 to be an issue")
	}
	if hasLatencyIssue(ModelStatsInfo{AvgLatencyMs: 100, ErrorRate: 0.01}) {
		t.Fatal("expected healthy stats to report no issue")
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := formatLatency(500); got != "500ms" {
		t.Fatalf("formatLatency(500) = %q", got)
	}
	if got := formatLatency(1500); got != "1.5s" {
		t.Fatalf("formatLatency(1500) = %q", got)
	}
	if got := formatErrorRate(0.123); got != "12.3%" {
		t.Fatalf("formatErrorRate(0.123) = %q", got)
	}
}

// --- taskTypeModelScore structured branch ---

func TestTaskTypeModelScore_Structured(t *testing.T) {
	cases := map[string]int{
		"gpt-4o":            5,
		"gpt-4.1-mini":      5,
		"gpt-5":             5,
		"claude-4-sonnet":   5,
		"claude-3-5-sonnet": 5,
		"gemini-2.5-pro":    5,
		"gemini-2.0-flash":  3,
		"deepseek-chat":     3,
		"qwen-max":          3,
		"glm-5":             3,
		"mistral-large":     1,
	}
	for model, want := range cases {
		if got := taskTypeModelScore(model, TaskStructured); got != want {
			t.Errorf("taskTypeModelScore(%q, TaskStructured) = %d, want %d", model, got, want)
		}
	}
}

// --- sort helpers ---

func TestSortCandidatesByTaskType(t *testing.T) {
	// len <= 1 returns immediately.
	single := []candidate{{name: "gpt-4o"}}
	sortCandidatesByTaskType(single, TaskToolCalling)

	// General chat returns immediately.
	general := []candidate{{name: "gpt-4-turbo"}, {name: "gpt-4o"}}
	sortCandidatesByTaskType(general, TaskGeneralChat)

	// Same task score falls back to quality then price.
	list := []candidate{
		{name: "deepseek-chat", price: ModelPriceInfo{Quality: 7, InputPricePer1M: 0.3}},
		{name: "deepseek-coder", price: ModelPriceInfo{Quality: 8, InputPricePer1M: 0.14}},
		{name: "deepseek-v4-pro", price: ModelPriceInfo{Quality: 8, InputPricePer1M: 0.5}},
	}
	sortCandidatesByTaskType(list, TaskToolCalling)
	if list[0].name != "deepseek-coder" || list[1].name != "deepseek-v4-pro" {
		t.Fatalf("unexpected candidate ordering: %+v", list)
	}
}

func TestSortRecommendationsByTaskType(t *testing.T) {
	// len <= 1 returns immediately.
	sortRecommendationsByTaskType([]Recommendation{{ToModel: "gpt-4o"}}, TaskVision)

	// General chat returns immediately.
	general := []Recommendation{{ToModel: "gpt-4-turbo"}, {ToModel: "gpt-4o"}}
	sortRecommendationsByTaskType(general, TaskGeneralChat)

	recs := []Recommendation{
		{ToModel: "deepseek-chat", SavingsUSD: 1},
		{ToModel: "claude-4-sonnet", SavingsUSD: 2},
		{ToModel: "gpt-4o", SavingsUSD: 3},
	}
	sortRecommendationsByTaskType(recs, TaskVision)
	if recs[0].ToModel != "gpt-4o" || recs[1].ToModel != "claude-4-sonnet" {
		t.Fatalf("unexpected recommendation ordering: %+v", recs)
	}
}

// --- normalize / decorate ---

func TestNormalizeTaskType(t *testing.T) {
	cases := map[string]string{
		TaskToolCalling:  TaskToolCalling,
		"tools":          TaskToolCalling,
		TaskStructured:   TaskStructured,
		"json":           TaskStructured,
		TaskLongContext:  TaskLongContext,
		TaskVision:       TaskVision,
		TaskBatchLowCost: TaskGeneralChat,
		"":               TaskGeneralChat,
		"whatever":       TaskGeneralChat,
	}
	for in, want := range cases {
		if got := normalizeTaskType(in); got != want {
			t.Errorf("normalizeTaskType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDecorateTaskTypeReason(t *testing.T) {
	if got := decorateTaskTypeReason("base", TaskGeneralChat); got != "base" {
		t.Errorf("general chat reason = %q", got)
	}
	for _, task := range []string{TaskToolCalling, TaskStructured, TaskLongContext, TaskVision} {
		if got := decorateTaskTypeReason("base", task); got == "base" {
			t.Errorf("expected decorated reason for %q", task)
		}
	}
}

// --- runtime parameter recommendations ---

func TestFindRuntimeParameterOptimizations(t *testing.T) {
	svc := &Service{}
	for _, task := range []string{TaskStructured, TaskLongContext, TaskBatchLowCost, TaskToolCalling} {
		recs := svc.findRuntimeParameterOptimizations(task)
		if len(recs) != 1 || recs[0].Type != "runtime_params" {
			t.Errorf("task %q: unexpected recs %+v", task, recs)
		}
	}
	if recs := svc.findRuntimeParameterOptimizations(TaskGeneralChat); len(recs) != 0 {
		t.Errorf("general chat should yield no runtime recs, got %+v", recs)
	}
}

// --- fallback chain enhancements ---

func TestFindFallbackChainEnhancements(t *testing.T) {
	cfg := config.AppConfig{
		ModelCombos: []config.ModelCombo{
			{Name: "empty", Steps: nil},
			{Name: "one", Steps: []config.ModelComboStep{{Model: "gpt-4o-mini"}}},
			{Name: "one-unknown", Steps: []config.ModelComboStep{{Model: "mystery-model"}}},
			{Name: "one-backup", Steps: []config.ModelComboStep{{Model: "gpt-4o-mini", StepRole: "backup"}}},
			{Name: "one-last", Steps: []config.ModelComboStep{{Model: "gpt-4o-mini", StepRole: "last_resort"}}},
			{Name: "two", Steps: []config.ModelComboStep{
				{Model: "gpt-4o", StepRole: "primary"},
				{Model: "gpt-4o-mini", StepRole: "backup"},
			}},
			{Name: "two-last", Steps: []config.ModelComboStep{
				{Model: "gpt-4o", StepRole: "primary"},
				{Model: "gpt-4o-mini", StepRole: "last_resort"},
			}},
		},
	}
	svc, _, _ := newTestHarness(t, cfg)

	recs := svc.findFallbackChainEnhancements(nil, TaskGeneralChat)
	byCombo := func(name string) []Recommendation {
		var out []Recommendation
		for _, r := range recs {
			if r.FromModel == name {
				out = append(out, r)
			}
		}
		return out
	}

	// "one": backup suggestion + missing-primary role suggestion.
	if got := len(byCombo("one")); got != 2 {
		t.Errorf("combo one: expected 2 recommendations, got %d (%+v)", got, byCombo("one"))
	}
	// "one-unknown": findBackupModel returns "" so only the role suggestion.
	if got := len(byCombo("one-unknown")); got != 1 {
		t.Errorf("combo one-unknown: expected 1 recommendation, got %d", got)
	}
	// "one-backup": backup already present, only role suggestion.
	if got := len(byCombo("one-backup")); got != 1 {
		t.Errorf("combo one-backup: expected 1 recommendation, got %d", got)
	}
	// "one-last": last_resort already present, only role suggestion.
	if got := len(byCombo("one-last")); got != 1 {
		t.Errorf("combo one-last: expected 1 recommendation, got %d", got)
	}
	// "two": last_resort suggestion only (primary exists).
	if got := len(byCombo("two")); got != 1 {
		t.Errorf("combo two: expected 1 recommendation, got %d", got)
	}
	// "two-last": nothing to suggest.
	if got := len(byCombo("two-last")); got != 0 {
		t.Errorf("combo two-last: expected 0 recommendations, got %d", got)
	}
	// "empty": skipped entirely.
	if got := len(byCombo("empty")); got != 0 {
		t.Errorf("combo empty: expected 0 recommendations, got %d", got)
	}
	for _, r := range recs {
		if r.Type != "fallback_chain" {
			t.Errorf("unexpected recommendation type %q", r.Type)
		}
	}
}

// --- findBackupModel ---

func TestFindBackupModel(t *testing.T) {
	pricing := initModelPricing()

	if got := findBackupModel("not-a-model", pricing); got != "" {
		t.Fatalf("unknown primary should return empty, got %q", got)
	}
	if got := findBackupModel("gpt-4o-mini", pricing); got == "" {
		t.Fatal("expected a cheaper backup for gpt-4o-mini")
	}

	// First pass finds nothing acceptable (quality too low), so the second
	// pass picks the cheapest cheaper model.
	custom := map[string]ModelPriceInfo{
		"A": {InputPricePer1M: 10, Quality: 5},
		"B": {InputPricePer1M: 5, Quality: 1},
		"C": {InputPricePer1M: 20, Quality: 9},
	}
	if got := findBackupModel("A", custom); got != "B" {
		t.Fatalf("expected fallback backup B, got %q", got)
	}
}
