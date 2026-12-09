package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIsMarketGrantChannelID covers Grant channel prefix detection.
func TestIsMarketGrantChannelID(t *testing.T) {
	if !IsMarketGrantChannelID(MarketGrantChannelPrefix + "grant-1") {
		t.Fatal("grant:// 前缀应判定为 Grant 通道")
	}
	if IsMarketGrantChannelID("ch-normal") {
		t.Fatal("普通通道不应判定为 Grant 通道")
	}
}

// TestEnsureOptimizationConfigBranches covers the branches of filling in the optimization config.
func TestEnsureOptimizationConfigBranches(t *testing.T) {
	// The config exists but scenarios are empty -> fill in the default scenarios.
	svc := newCoverageService(t, AppConfig{Optimizations: &OptimizationConfig{}})
	svc.ensureOptimizationConfig()
	if len(svc.config.Optimizations.Scenarios) != len(defaultOptimizationScenarios()) {
		t.Fatalf("默认场景未补齐: %d", len(svc.config.Optimizations.Scenarios))
	}

	// Some scenarios already exist and ActiveScenario is not normalized -> append missing scenarios and normalize.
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

// TestLoadOrDefaultReturnsError covers the error branch when loading a corrupt config (the config path is a directory).
func TestLoadOrDefaultReturnsError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	// Create the config path itself as a directory: reading fails, and the subsequent repair write also fails, so LoadOrDefault ultimately returns an error.
	if err := os.MkdirAll(defaultConfigPath(), 0o700); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	if _, err := LoadOrDefault(); err == nil {
		t.Fatal("配置路径不可读时应返回错误")
	}
}

// TestSaveLockedFailClosed covers the fail-closed and retry paths when credential writing fails.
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
	// The second save should retry pending first, and return an error if it still fails.
	if err := svc.saveLocked(); err == nil {
		t.Fatal("pending 重试失败时 saveLocked 应返回错误")
	}
}

// TestWriteFileAtomicErrors covers the error branches of atomic writing.
func TestWriteFileAtomicErrors(t *testing.T) {
	// Target directory does not exist -> CreateTemp fails.
	if err := writeFileAtomic(filepath.Join(t.TempDir(), "missing", "config.json"), []byte("x"), 0o600); err == nil {
		t.Fatal("目录不存在时应返回错误")
	}

	// Target path already exists as a directory -> Rename fails.
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	if err := writeFileAtomic(target, []byte("x"), 0o600); err == nil {
		t.Fatal("目标为目录时应返回错误")
	}
}

// TestDefaultConfigPathHomeUnset covers the fallback path when $HOME is empty.
func TestDefaultConfigPathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	if got := defaultConfigPath(); got != "seasagi-config.json" {
		t.Fatalf("defaultConfigPath = %q, want seasagi-config.json", got)
	}
}

// TestGetResponseCacheConfigNormalizes covers normalizing zero-value TTL / caps on read.
func TestGetResponseCacheConfigNormalizes(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	svc.config.ResponseCache = &ResponseCacheConfig{Enabled: true}
	got := svc.GetResponseCacheConfig()
	if got.TTLSeconds != 300 || got.MaxEntries != 1000 {
		t.Fatalf("零值未归一化: %+v", got)
	}
}

// TestSetMITMRoutingConfigInvalid covers rejecting an invalid MITM config.
func TestSetMITMRoutingConfigInvalid(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.SetMITMRoutingConfig(MITMRoutingConfig{DefaultAction: "bogus"}); err == nil {
		t.Fatal("非法 default_action 应返回错误")
	}
}

// TestSetPlatformAPIBaseURLRejectsLinkLocal covers rejecting an https link-local address.
func TestSetPlatformAPIBaseURLRejectsLinkLocal(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.SetPlatformAPIBaseURL("https://169.254.169.254"); err == nil {
		t.Fatal("链路本地地址应被拒绝")
	}
}

// TestValidateChannelBaseURLEmpty covers passing through an empty base_url directly.
func TestValidateChannelBaseURLEmpty(t *testing.T) {
	if err := validateChannelBaseURL("   "); err != nil {
		t.Fatalf("空 base_url 应放行: %v", err)
	}
}

// TestGetSettingTrueAndFalse covers both the true and false paths of boolean settings.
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

// TestDefaultModuleStatesResponseCacheBranch covers the branch when the response cache config exists in the default module states.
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
