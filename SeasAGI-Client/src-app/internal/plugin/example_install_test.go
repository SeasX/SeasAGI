package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExamplePluginInstalls verifies the shipped example plugin package
// (examples/plugins/hello-audit) passes the local install path.
func TestExamplePluginInstalls(t *testing.T) {
	example := filepath.Join("..", "..", "examples", "plugins", "hello-audit", "plugin.json")
	if _, err := os.Stat(example); err != nil {
		t.Skipf("example plugin not present: %v", err)
	}
	dir := t.TempDir()
	data, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewPluginStore(t.TempDir())
	if err := store.InstallFromLocal(dir); err != nil {
		t.Fatalf("InstallFromLocal(example): %v", err)
	}
	installed := store.ListInstalled()
	if len(installed) != 1 || installed[0].Manifest.Name != "hello-audit" {
		t.Fatalf("unexpected installed list: %+v", installed)
	}
}
