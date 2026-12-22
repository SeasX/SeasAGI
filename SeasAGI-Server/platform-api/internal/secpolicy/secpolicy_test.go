package secpolicy

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// stubOutput replaces the logger, random source, and exit hook, returns a recorder for assertions, and restores everything when the case ends.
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

// clearRequiredSecrets clears all required secret env vars (t.Setenv restores them automatically).
func clearRequiredSecrets(t *testing.T) {
	t.Helper()
	for _, name := range requiredSecrets {
		t.Setenv(name, "")
	}
}

// strongSecret returns a secret that satisfies the length rule and contains no weak patterns.
func strongSecret(seed string) string {
	return seed + "-0123456789abcdef0123456789abcdef"
}

// Development mode is assumed only when GIN_MODE=debug or SEASAGI_ALLOW_DEV_SECRETS=1.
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

// In production a strong enough secret should pass validation without any log output.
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

// In production a missing or weak secret must log an error and abort startup.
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

// In production, when everything is missing, only the missing error is logged and nothing is auto-filled.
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

// In development a missing secret is auto-generated and startup continues.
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

// In development, a failing random source skips that secret with a warning and still does not abort.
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

// In development a weak secret only produces a warning and does not abort.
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

// weakSecretReason covers empty, too short, weak patterns, and strong secrets.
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
	// Case insensitive
	if reason := weakSecretReason("X", "DEFAULT"+strings.Repeat("b", 40)); reason == "" {
		t.Fatal("weak pattern match should be case-insensitive")
	}
	if reason := weakSecretReason("X", strongSecret("strong")); reason != "" {
		t.Fatalf("strong secret reported weak: %q", reason)
	}
}

// CheckStartupSecrets must name every missing secret so the operator sees
// exactly what to configure (regression test for the silent exit on startup).
func TestCheckStartupSecretsProductionAllMissing(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	clearRequiredSecrets(t)

	err := CheckStartupSecrets()
	if err == nil {
		t.Fatal("expected an error when all secrets are missing")
	}
	for _, name := range requiredSecrets {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("error should name %s, got: %v", name, err)
		}
	}
}

// A weak secret must be reported by name, together with the missing ones.
func TestCheckStartupSecretsProductionWeakAndMissing(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	clearRequiredSecrets(t)
	t.Setenv("JWT_SECRET", "short")

	err := CheckStartupSecrets()
	if err == nil {
		t.Fatal("expected an error for a weak secret")
	}
	if !strings.Contains(err.Error(), "JWT_SECRET") {
		t.Fatalf("error should name the weak JWT_SECRET, got: %v", err)
	}
	if !strings.Contains(err.Error(), "ADMIN_SECRET") {
		t.Fatalf("error should name the missing ADMIN_SECRET, got: %v", err)
	}
}

// Strong secrets pass the check.
func TestCheckStartupSecretsProductionStrong(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	for _, name := range requiredSecrets {
		t.Setenv(name, strongSecret(strings.ToLower(name)))
	}

	if err := CheckStartupSecrets(); err != nil {
		t.Fatalf("expected nil for strong secrets, got: %v", err)
	}
}

// Development mode never blocks startup: secrets are auto-generated instead.
func TestCheckStartupSecretsDevMode(t *testing.T) {
	t.Setenv("GIN_MODE", "debug")
	clearRequiredSecrets(t)

	if err := CheckStartupSecrets(); err != nil {
		t.Fatalf("expected nil in dev mode, got: %v", err)
	}
}
