package deeplink

import "testing"

// TestHandleParseError covers the path where Handle returns an error directly when URL parsing fails.
func TestHandleParseError(t *testing.T) {
	m := NewManager()
	if err := m.Handle("https://example.com/import-provider"); err == nil {
		t.Fatal("expected error when parsing an unsupported scheme")
	}
}

// TestRegisterURLSchemeDispatch covers RegisterURLScheme's dispatch across all platform branches.
// Each branch is triggered by temporarily replacing runtimeGOOS, whose default is the real runtime.GOOS; this is a behavior-preserving test hook.
func TestRegisterURLSchemeDispatch(t *testing.T) {
	orig := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = orig })

	for _, goos := range []string{"darwin", "linux", "windows"} {
		runtimeGOOS = goos
		if err := RegisterURLScheme(); err != nil {
			t.Fatalf("RegisterURLScheme on %s returned error: %v", goos, err)
		}
	}
}
