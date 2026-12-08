package secpolicy

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
)

// Logging, randomness and process-exit hooks are package-level variables only so
// tests can observe warning/fatal output and simulate rand failures without
// touching the real logger or exiting. Production behavior is unchanged.
var (
	logWarningf = logging.Warningf
	logErrorf   = logging.Errorf
	logFatal    = logging.Fatal
	randRead    = rand.Read
)

// weakPatterns are substrings that indicate a placeholder, default or
// previously shipped development secret.
var weakPatterns = []string{
	"change-me",
	"change-in-production",
	"default",
	"xxxxxxxx",
	"sk_test_xxx",
	"placeholder",
	"your-",
	"example",
	"seasagi-dev-",
	"seasagi-market-default",
}

// minSecretLength is the minimum acceptable length for production secrets.
const minSecretLength = 16

// requiredSecrets are the shared secrets that must be explicitly configured in
// platform-api production. They must not be auto-generated when missing: a
// built-in default is equivalent to a public key, and auto-generation makes the
// key drift across restarts.
var requiredSecrets = []string{
	"JWT_SECRET",
	"JWT_REFRESH_SECRET",
	"ADMIN_SECRET",
	"SEASAGI_DATA_KEY",
}

// devMode reports whether development-time secret auto-filling is allowed.
func devMode() bool {
	return os.Getenv("GIN_MODE") == "debug" || os.Getenv("SEASAGI_ALLOW_DEV_SECRETS") == "1"
}

// ensureSecrets is for development mode only: it generates random values for
// empty secrets so the service can start locally.
func ensureSecrets() {
	for _, name := range requiredSecrets {
		if os.Getenv(name) == "" {
			b := make([]byte, 32)
			if _, err := randRead(b); err != nil {
				_ = logWarningf("failed to auto-generate %s: %v", name, err)
				continue
			}
			os.Setenv(name, hex.EncodeToString(b))
			_ = logWarningf("[dev] %s not set — auto-generated a random secret. Set it explicitly in production via .env.", name)
		}
	}
}

// ValidateStartup validates production secrets: missing or weak values always
// abort startup. In development mode (GIN_MODE=debug or
// SEASAGI_ALLOW_DEV_SECRETS=1) it only warns and auto-fills.
func ValidateStartup() {
	isDebug := devMode()
	if isDebug {
		ensureSecrets()
	}

	var missing, weak []string
	for _, name := range requiredSecrets {
		val := strings.TrimSpace(os.Getenv(name))
		if val == "" {
			missing = append(missing, name)
			continue
		}
		if reason := weakSecretReason(name, val); reason != "" {
			weak = append(weak, name+" ("+reason+")")
		}
	}

	if len(missing) == 0 && len(weak) == 0 {
		return
	}

	if isDebug {
		if len(missing) > 0 {
			_ = logWarningf("[dev] missing secrets: %v", missing)
		}
		if len(weak) > 0 {
			_ = logWarningf("[dev] weak secrets: %v", weak)
		}
		return
	}

	if len(missing) > 0 {
		_ = logErrorf("FATAL: missing required secrets: %v", missing)
	}
	if len(weak) > 0 {
		_ = logErrorf("FATAL: weak secrets: %v", weak)
	}
	logFatal("Startup aborted: required secrets are missing or weak in production mode. Set explicit strong values in .env before starting.")
}

// weakSecretReason returns a non-empty string if the secret value is weak.
func weakSecretReason(name, val string) string {
	if val == "" {
		return "not set (empty)"
	}
	if len(val) < minSecretLength {
		return "too short (minimum 16 characters)"
	}
	valLower := strings.ToLower(val)
	for _, pattern := range weakPatterns {
		if strings.Contains(valLower, pattern) {
			return "contains weak pattern '" + pattern + "' — looks like a placeholder or default value"
		}
	}
	return ""
}
