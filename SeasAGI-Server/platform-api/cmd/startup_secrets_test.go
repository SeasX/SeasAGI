package cmd

import (
	"strings"
	"testing"
)

// Regression test for the silent startup exit: in production mode with the
// required secrets missing, Execute must return an error naming the missing
// secrets instead of the process dying without any visible message. The
// check runs before database init or port binding, so this never starts a
// server.
func TestExecuteFailsWithNamedSecretsWhenMissing(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "")
	for _, name := range []string{"JWT_SECRET", "JWT_REFRESH_SECRET", "ADMIN_SECRET", "SEASAGI_DATA_KEY"} {
		t.Setenv(name, "")
	}

	err := Execute()
	if err == nil {
		t.Fatal("expected Execute to fail when required secrets are missing")
	}
	for _, name := range []string{"JWT_SECRET", "ADMIN_SECRET"} {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("error should name %s, got: %v", name, err)
		}
	}
}
