package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIsMarketGrantChannelID 覆盖 Grant 通道前缀判定。
func TestIsMarketGrantChannelID(t *testing.T) {
	if !IsMarketGrantChannelID(MarketGrantChannelPrefix + "grant-1") {
		t.Fatal("grant:// 前缀应判定为 Grant 通道")
	}
	if IsMarketGrantChannelID("ch-normal") {
		t.Fatal("普通通道不应判定为 Grant 通道")
	}
}

// TestEnsureOptimizationConfigBranches 覆盖优化配置补齐的各分支。
func TestEnsureOptimizationConfigBranches(t *testing.T) {
	// 配置存在但场景为空 -> 补齐默认场景。
	svc := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{}})
	svc.ensureOptimizationConfig()
	if len(svc.config.Optimizations.Scenarios) != len(defaultOptimizationScenarios()) {
		t.Fatalf("默认场景未补齐: %d", len(svc.config.Optimizations.Scenarios))
	}

	// 已存在部分场景且 ActiveScenario 未归一化 -> 追加缺失场景并归一化。
	svc2 := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{
		Scenarios:      []OptimizationScenario{{TaskType: "general_chat"}},
		ActiveScenario: "General",
	}})
	svc2.ensureOptimizationConfig()
	if len(svc2.config.Optimizations.Scenarios) != len(defaultOptimizationScenarios()) {
		t.Fatalf("缺失场景未追加: %d", len(svc2.config.Optimizations.Scenarios))
	}
	if svc2.config.Optimizations.ActiveScenario != "general_chat" {
		t.Fatalf("ActiveScenario 未归一化: %q", svc2.config.Optimizations.ActiveScenario)
	}
}

// TestLoadOrDefaultReturnsError 覆盖加载损坏配置（配置路径为目录）时的错误分支。
func TestLoadOrDefaultReturnsError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// 将配置路径本身创建为目录：读取失败，且其后的修复写入也会失败，最终 LoadOrDefault 返回错误。
	if err := os.MkdirAll(defaultConfigPath(), 0o700); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	if _, err := LoadOrDefault(); err == nil {
		t.Fatal("配置路径不可读时应返回错误")
	}
}

// TestSaveLockedFailClosed 覆盖凭证写入失败时的 fail-closed 与重试路径。
func TestSaveLockedFailClosed(t *testing.T) {
	store := newToggleCredentialStore()
	store.failSaveChannelKey = true
	store.failSaveChannelKeys = true
	store.failSaveSecret = true

	svc := newCoverageService(t, AppConfig{})
	svc.secrets = store
	svc.channels = []Channel{{ChannelID: "ch1", APIKey: "sk"}}

	if err := svc.saveLocked(); err == nil {
		t.Fatal("凭证写入失败时 saveLocked 应返回错误")
	}
	if len(svc.pendingSecrets) != 1 {
		t.Fatal("失败凭证应被记入 pending 以便重试")
	}
	// 第二次保存应先重试 pending，仍然失败则返回错误。
	if err := svc.saveLocked(); err == nil {
		t.Fatal("pending 重试失败时 saveLocked 应返回错误")
	}
}

// TestWriteFileAtomicErrors 覆盖原子写入的错误分支。
func TestWriteFileAtomicErrors(t *testing.T) {
	// 目标目录不存在 -> CreateTemp 失败。
	if err := writeFileAtomic(filepath.Join(t.TempDir(), "missing", "config.json"), []byte("x"), 0o600); err == nil {
		t.Fatal("目录不存在时应返回错误")
	}

	// 目标路径已存在为目录 -> Rename 失败。
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	if err := writeFileAtomic(target, []byte("x"), 0o600); err == nil {
		t.Fatal("目标为目录时应返回错误")
	}
}

// TestDefaultConfigPathHomeUnset 覆盖 $HOME 为空时的兜底路径。
func TestDefaultConfigPathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	if got := defaultConfigPath(); got != "seasagi-config.json" {
		t.Fatalf("defaultConfigPath = %q, want seasagi-config.json", got)
	}
}

// TestGetResponseCacheConfigNormalizes 覆盖读取时对零值 TTL / 上限的归一化。
func TestGetResponseCacheConfigNormalizes(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	svc.config.ResponseCache = &ResponseCacheConfig{Enabled: true}
	got := svc.GetResponseCacheConfig()
	if got.TTLSeconds != 300 || got.MaxEntries != 1000 {
		t.Fatalf("零值未归一化: %+v", got)
	}
}

// TestSetMITMRoutingConfigInvalid 覆盖非法 MITM 配置被拒绝。
func TestSetMITMRoutingConfigInvalid(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.SetMITMRoutingConfig(MITMRoutingConfig{DefaultAction: "bogus"}); err == nil {
		t.Fatal("非法 default_action 应返回错误")
	}
}

// TestSetPlatformAPIBaseURLRejectsLinkLocal 覆盖 https 链路本地地址被拒绝。
func TestSetPlatformAPIBaseURLRejectsLinkLocal(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.SetPlatformAPIBaseURL("https://169.254.169.254"); err == nil {
		t.Fatal("链路本地地址应被拒绝")
	}
}

// TestValidateChannelBaseURLEmpty 覆盖空 base_url 直接放行。
func TestValidateChannelBaseURLEmpty(t *testing.T) {
	if err := validateChannelBaseURL("   "); err != nil {
		t.Fatalf("空 base_url 应放行: %v", err)
	}
}

// TestGetSettingTrueAndFalse 覆盖布尔设置的真假两路。
func TestGetSettingTrueAndFalse(t *testing.T) {
	svc := newCoverageService(t, AppConfig{AutoUpdate: true, AnalyticsEnabled: true})
	if got := svc.GetSetting("auto_update"); got != "true" {
		t.Fatalf("auto_update = %q, want true", got)
	}
	if got := svc.GetSetting("analytics_enabled"); got != "true" {
		t.Fatalf("analytics_enabled = %q, want true", got)
	}
	svc.config.AutoUpdate = false
	svc.config.AnalyticsEnabled = false
	if got := svc.GetSetting("auto_update"); got != "false" {
		t.Fatalf("auto_update = %q, want false", got)
	}
	if got := svc.GetSetting("analytics_enabled"); got != "false" {
		t.Fatalf("analytics_enabled = %q, want false", got)
	}
}

// TestDefaultModuleStatesResponseCacheBranch 覆盖默认模块状态下响应缓存配置存在时的分支。
func TestDefaultModuleStatesResponseCacheBranch(t *testing.T) {
	states := defaultModuleStates(AppConfig{ResponseCache: &ResponseCacheConfig{Enabled: false}})
	if states.Cache {
		t.Fatal("ResponseCache.Enabled=false 时 cache 应为 false")
	}
	states = defaultModuleStates(AppConfig{ResponseCache: &ResponseCacheConfig{Enabled: true}})
	if !states.Cache {
		t.Fatal("ResponseCache.Enabled=true 时 cache 应为 true")
	}
}
