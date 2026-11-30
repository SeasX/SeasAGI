package secpolicy

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// stubOutput 替换日志、随机数与退出钩子，返回记录器供断言，并在用例结束时还原。
type stubOutput struct {
	warnings []string
	errors   []string
	fatals   []string
}

func stubOutputHooks(t *testing.T) *stubOutput {
	t.Helper()
	s := &stubOutput{}
	origWarn, origErr, origFatal, origRand := logWarningf, logErrorf, logFatal, randRead
	logWarningf = func(format string, args ...any) error {
		s.warnings = append(s.warnings, format)
		return nil
	}
	logErrorf = func(format string, args ...any) error {
		s.errors = append(s.errors, format)
		return nil
	}
	logFatal = func(msg string) { s.fatals = append(s.fatals, msg) }
	t.Cleanup(func() {
		logWarningf, logErrorf, logFatal, randRead = origWarn, origErr, origFatal, origRand
	})
	return s
}

// clearRequiredSecrets 清空所有必填密钥环境变量（t.Setenv 自动还原）。
func clearRequiredSecrets(t *testing.T) {
	t.Helper()
	for _, name := range requiredSecrets {
		t.Setenv(name, "")
	}
}

// strongSecret 返回一个满足长度且不含弱模式的密钥。
func strongSecret(seed string) string {
	return seed + "-0123456789abcdef0123456789abcdef"
}

// 仅当 GIN_MODE=debug 或 SEASAGI_ALLOW_DEV_SECRETS=1 时才视为开发模式。
func TestDevMode(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	if devMode() {
		t.Fatal("devMode should be false without debug flags")
	}

	t.Setenv("GIN_MODE", "debug")
	if !devMode() {
		t.Fatal("devMode should be true when GIN_MODE=debug")
	}

	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "1")
	if !devMode() {
		t.Fatal("devMode should be true when SEASAGI_ALLOW_DEV_SECRETS=1")
	}
}

// 生产模式下强度足够的密钥应通过校验且不产生任何日志。
func TestValidateStartupProductionStrongSecrets(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	for _, name := range requiredSecrets {
		t.Setenv(name, strongSecret(strings.ToLower(name)))
	}

	ValidateStartup()

	if len(stub.fatals) != 0 || len(stub.errors) != 0 || len(stub.warnings) != 0 {
		t.Fatalf("unexpected logs: %+v", stub)
	}
}

// 生产模式缺少或弱密钥时必须记录错误并中止启动。
func TestValidateStartupProductionMissingAndWeak(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	clearRequiredSecrets(t)
	t.Setenv("JWT_SECRET", "short")
	t.Setenv("ADMIN_SECRET", "change-me-in-production")

	ValidateStartup()

	if len(stub.fatals) != 1 {
		t.Fatalf("expected one fatal log, got %v", stub.fatals)
	}
	if len(stub.errors) != 2 {
		t.Fatalf("expected missing+weak error logs, got %v", stub.errors)
	}
}

// 生产模式全部缺失时只记录 missing 错误，不做自动填充。
func TestValidateStartupProductionAllMissing(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	clearRequiredSecrets(t)

	ValidateStartup()

	if len(stub.errors) != 1 {
		t.Fatalf("expected only missing error log, got %v", stub.errors)
	}
	for _, name := range requiredSecrets {
		if os.Getenv(name) != "" {
			t.Fatalf("%s should not be auto-generated in production", name)
		}
	}
}

// 生产模式仅存在弱密钥时只记录 weak 错误并中止。
func TestValidateStartupProductionWeakOnly(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	for _, name := range requiredSecrets {
		t.Setenv(name, strongSecret(strings.ToLower(name)))
	}
	t.Setenv(requiredSecrets[0], "short")

	ValidateStartup()

	if len(stub.fatals) != 1 {
		t.Fatalf("expected one fatal log, got %v", stub.fatals)
	}
	if len(stub.errors) != 1 {
		t.Fatalf("expected only weak error log, got %v", stub.errors)
	}
}

// 开发模式缺失密钥时自动生成随机值并继续启动。
func TestValidateStartupDevAutoGenerate(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "debug")
	clearRequiredSecrets(t)

	ValidateStartup()

	if len(stub.fatals) != 0 {
		t.Fatalf("dev mode must not abort: %v", stub.fatals)
	}
	for _, name := range requiredSecrets {
		if len(os.Getenv(name)) != 64 {
			t.Fatalf("%s = %q, want 64 hex chars", name, os.Getenv(name))
		}
	}
}

// 开发模式随机数生成失败时跳过该密钥并告警，仍不中止。
func TestValidateStartupDevRandFailure(t *testing.T) {
	stub := stubOutputHooks(t)
	randRead = func([]byte) (int, error) { return 0, errors.New("no entropy") }
	t.Setenv("GIN_MODE", "debug")
	clearRequiredSecrets(t)

	ValidateStartup()

	if len(stub.fatals) != 0 {
		t.Fatalf("dev mode must not abort: %v", stub.fatals)
	}
	if len(stub.warnings) < len(requiredSecrets)+1 {
		t.Fatalf("expected per-secret warnings plus missing summary, got %v", stub.warnings)
	}
	for _, name := range requiredSecrets {
		if os.Getenv(name) != "" {
			t.Fatalf("%s should stay empty when rand fails", name)
		}
	}
}

// 开发模式存在弱密钥时仅告警，不中止。
func TestValidateStartupDevWeakSecrets(t *testing.T) {
	stub := stubOutputHooks(t)
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "1")
	for _, name := range requiredSecrets {
		t.Setenv(name, "short")
	}

	ValidateStartup()

	if len(stub.fatals) != 0 {
		t.Fatalf("dev mode must not abort: %v", stub.fatals)
	}
	if len(stub.warnings) != 1 {
		t.Fatalf("expected one weak-secret warning, got %v", stub.warnings)
	}
}

// weakSecretReason 覆盖空值、过短、弱模式与强密钥。
func TestWeakSecretReason(t *testing.T) {
	if reason := weakSecretReason("X", ""); reason == "" {
		t.Fatal("empty secret must be reported weak")
	}
	if reason := weakSecretReason("X", "short"); !strings.Contains(reason, "too short") {
		t.Fatalf("short secret reason = %q", reason)
	}
	for _, pattern := range weakPatterns {
		val := pattern + strings.Repeat("a", 40)
		if reason := weakSecretReason("X", val); reason == "" {
			t.Fatalf("pattern %q should be reported weak", pattern)
		}
	}
	// 大小写不敏感
	if reason := weakSecretReason("X", "DEFAULT"+strings.Repeat("b", 40)); reason == "" {
		t.Fatal("weak pattern match should be case-insensitive")
	}
	if reason := weakSecretReason("X", strongSecret("strong")); reason != "" {
		t.Fatalf("strong secret reported weak: %q", reason)
	}
}
