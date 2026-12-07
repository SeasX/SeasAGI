package config

import (
	"path/filepath"
	"testing"
)

// newCoverageService builds an isolated Service (temp directory + in-memory credential store), avoiding touching the real keychain and user config.
func newCoverageService(t *testing.T, cfg AppConfig) *Service {
	t.Helper()
	return &Service{
		config:         cfg,
		channels:       []Channel{},
		path:           filepath.Join(t.TempDir(), "config.json"),
		secrets:        newFakeCredentialStore(),
		pendingSecrets: make(map[string]pendingChannelSecrets),
		savedSecretSig: make(map[string]string),
	}
}

func TestRateLimitConfigRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})

	def := svc.GetRateLimitConfig()
	if def.Enabled || def.DefaultRPM != 60 || def.MinIntervalMs != 350 || def.MaxConcurrent != 6 || def.MaxWaitMs != 15000 {
		t.Fatalf("默认限流配置不符: %+v", def)
	}

	want := RateLimitConfig{
		Enabled:          true,
		DefaultRPM:       10,
		ChannelOverrides: map[string]*ChannelRateLimit{"c1": {RPM: 5}},
	}
	if err := svc.SetRateLimitConfig(want); err != nil {
		t.Fatalf("SetRateLimitConfig: %v", err)
	}
	got := svc.GetRateLimitConfig()
	if !got.Enabled || got.DefaultRPM != 10 || got.ChannelOverrides["c1"].RPM != 5 {
		t.Fatalf("限流配置往返不一致: %+v", got)
	}
}

func TestResponseCacheConfigRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})

	def := svc.GetResponseCacheConfig()
	if def.Enabled || def.TTLSeconds != 300 || def.MaxEntries != 1000 {
		t.Fatalf("默认响应缓存配置不符: %+v", def)
	}

	// Zero values should be normalized to the default TTL / caps.
	if err := svc.SetResponseCacheConfig(ResponseCacheConfig{Enabled: true}); err != nil {
		t.Fatalf("SetResponseCacheConfig: %v", err)
	}
	got := svc.GetResponseCacheConfig()
	if !got.Enabled || got.TTLSeconds != 300 || got.MaxEntries != 1000 {
		t.Fatalf("零值缓存配置未归一化: %+v", got)
	}

	// Explicit values should be persisted.
	if err := svc.SetResponseCacheConfig(ResponseCacheConfig{Enabled: true, TTLSeconds: 60, MaxEntries: 10}); err != nil {
		t.Fatalf("SetResponseCacheConfig: %v", err)
	}
	got = svc.GetResponseCacheConfig()
	if got.TTLSeconds != 60 || got.MaxEntries != 10 {
		t.Fatalf("缓存配置未持久化: %+v", got)
	}
}

func TestTLSFingerprintProfileRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.SetTLSFingerprintProfile("chrome_124"); err != nil {
		t.Fatalf("SetTLSFingerprintProfile: %v", err)
	}
	if got := svc.GetConfig().TLSFingerprintProfile; got != "chrome_124" {
		t.Fatalf("TLSFingerprintProfile = %q, want chrome_124", got)
	}
}

func TestSelectedGrantRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if svc.GetSelectedGrantID() != "" || svc.GetSelectedGrantRelayURL() != "" {
		t.Fatal("默认 Grant 应均为空")
	}
	if err := svc.SetSelectedGrant("grant-1", "https://relay.example.com/grant-1"); err != nil {
		t.Fatalf("SetSelectedGrant: %v", err)
	}
	if svc.GetSelectedGrantID() != "grant-1" || svc.GetSelectedGrantRelayURL() != "https://relay.example.com/grant-1" {
		t.Fatalf("Grant 往返不一致: %q %q", svc.GetSelectedGrantID(), svc.GetSelectedGrantRelayURL())
	}
}

func TestMarketGrantStatuses(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if got := svc.MarketGrantStatus("missing"); got != "" {
		t.Fatalf("未知 Grant 状态应为空, got %q", got)
	}
	svc.SetMarketGrantStatuses(map[string]string{"g1": "active"})
	svc.SetMarketGrantStatuses(map[string]string{"g2": "exhausted"})
	if svc.MarketGrantStatus("g1") != "active" || svc.MarketGrantStatus("g2") != "exhausted" {
		t.Fatalf("Grant 状态未合并: %q %q", svc.MarketGrantStatus("g1"), svc.MarketGrantStatus("g2"))
	}
}

func TestGrantFallbackToBYOKRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if svc.GetGrantFallbackToBYOK() {
		t.Fatal("GrantFallbackToBYOK 默认应为 false")
	}
	if err := svc.SetGrantFallbackToBYOK(true); err != nil {
		t.Fatalf("SetGrantFallbackToBYOK: %v", err)
	}
	if !svc.GetGrantFallbackToBYOK() {
		t.Fatal("GrantFallbackToBYOK 应为 true")
	}
}

func TestMarketNodeConfigRoundTrip(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if got := svc.GetMarketNodeConfig(); got.NodeID != "" {
		t.Fatalf("默认 MarketNode 应为零值, got %+v", got)
	}
	want := MarketNodeConfig{NodeID: "node-1", NodeURL: "https://node.example.com", Enabled: true}
	if err := svc.SetMarketNodeConfig(want); err != nil {
		t.Fatalf("SetMarketNodeConfig: %v", err)
	}
	got := svc.GetMarketNodeConfig()
	if got.NodeID != "node-1" || !got.Enabled {
		t.Fatalf("MarketNode 往返不一致: %+v", got)
	}
}

func TestActiveOptimizationScenarioBranches(t *testing.T) {
	if _, ok := ActiveOptimizationScenario(nil); ok {
		t.Fatal("nil 配置应返回 false")
	}
	if _, ok := ActiveOptimizationScenario(&OptimizationConfig{ActiveScenario: ""}); ok {
		t.Fatal("空 ActiveScenario 应返回 false")
	}
	if _, ok := ActiveOptimizationScenario(&OptimizationConfig{
		ActiveScenario: "vision",
		Scenarios:      []OptimizationScenario{{TaskType: "general_chat"}},
	}); ok {
		t.Fatal("ActiveScenario 不在场景列表中应返回 false")
	}
}

func TestSetActiveOptimizationScenarioNilConfig(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	// Automatically fill in the default scenarios when the optimization config is not enabled.
	if err := svc.SetActiveOptimizationScenario("vision"); err != nil {
		t.Fatalf("SetActiveOptimizationScenario: %v", err)
	}
	if active, _ := svc.GetOptimizationScenarios(); active != "vision" {
		t.Fatalf("active = %q, want vision", active)
	}
}

func TestSetActiveOptimizationScenarioAppendsKnownDefault(t *testing.T) {
	svc := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{
		Scenarios: []OptimizationScenario{{TaskType: "general_chat"}},
	}})
	if err := svc.SetActiveOptimizationScenario("vision"); err != nil {
		t.Fatalf("SetActiveOptimizationScenario: %v", err)
	}
	_, scenarios := svc.GetOptimizationScenarios()
	found := false
	for _, sc := range scenarios {
		if sc.TaskType == "vision" {
			found = true
		}
	}
	if !found {
		t.Fatal("已知默认场景应被追加")
	}
}

func TestUpdateOptimizationScenarioBranches(t *testing.T) {
	// When the optimization config is not enabled, create the default config first, then update the default scenario in it.
	svc := newCoverageService(t, AppConfig{})
	got, err := svc.UpdateOptimizationScenario(OptimizationScenario{TaskType: "general", ComboName: "c1", SystemPrompt: "hi"})
	if err != nil {
		t.Fatalf("更新（nil 配置）: %v", err)
	}
	if got.TaskType != "general_chat" {
		t.Fatalf("TaskType 未归一化: %q", got.TaskType)
	}

	if _, err := svc.UpdateOptimizationScenario(OptimizationScenario{}); err == nil {
		t.Fatal("空 task_type 应报错")
	}
	if _, err := svc.UpdateOptimizationScenario(OptimizationScenario{TaskType: "totally_unknown"}); err == nil {
		t.Fatal("未知场景应报错")
	}
}

func TestUpdateOptimizationScenarioAppendsMissingKnown(t *testing.T) {
	svc := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{
		Scenarios: []OptimizationScenario{{TaskType: "general_chat"}},
	}})
	got, err := svc.UpdateOptimizationScenario(OptimizationScenario{TaskType: "vision", ComboName: "v"})
	if err != nil {
		t.Fatalf("追加已知默认场景: %v", err)
	}
	if got.ComboName != "v" {
		t.Fatalf("got %+v", got)
	}
}

func TestResetOptimizationScenarioBranches(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if _, err := svc.ResetOptimizationScenario("nope"); err == nil {
		t.Fatal("未知场景应报错")
	}

	// nil config branch.
	svc2 := newCoverageService(t, AppConfig{})
	def, err := svc2.ResetOptimizationScenario("vision")
	if err != nil {
		t.Fatalf("nil 配置 reset: %v", err)
	}
	if def.TaskType != "vision" {
		t.Fatalf("got %+v", def)
	}

	// The scenario list exists but lacks the target scenario -> append branch.
	svc3 := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{
		Scenarios: []OptimizationScenario{{TaskType: "general_chat"}},
	}})
	if _, err := svc3.ResetOptimizationScenario("vision"); err != nil {
		t.Fatalf("追加 reset: %v", err)
	}
}
