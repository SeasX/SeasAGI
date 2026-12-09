package agentconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const testEndpoint = "http://127.0.0.1:8484/api"

func writeJSON(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readJSONMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return doc
}

func claudeConfigPath(home string) string {
	return filepath.Join(home, ".claude", "settings.json")
}

func TestDetect(t *testing.T) {
	home := t.TempDir()

	installed, path := Detect(AgentClaudeCode, home)
	if installed {
		t.Error("expected claude-code to be uninstalled")
	}
	if path != claudeConfigPath(home) {
		t.Errorf("unexpected path: %s", path)
	}

	writeJSON(t, path, `{"env":{}}`, 0o644)

	installed, path = Detect(AgentClaudeCode, home)
	if !installed {
		t.Error("expected claude-code to be installed")
	}

	installed, codexPath := Detect(AgentCodex, home)
	if installed {
		t.Error("expected codex to be uninstalled")
	}
	if codexPath != filepath.Join(home, ".codex", "config.json") {
		t.Errorf("unexpected codex path: %s", codexPath)
	}

	if installed, path := Detect(AgentKind("unknown"), home); installed || path != "" {
		t.Errorf("expected unsupported agent to report not installed, got %v %q", installed, path)
	}
}

func TestConnectPreservesOtherFieldsAndBacksUp(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	original := `{
  "env": {
    "ANTHROPIC_API_KEY": "sk-original",
    "ANTHROPIC_MODEL": "claude-sonnet-4"
  },
  "theme": "dark",
  "max_tokens": 4096
}
`
	writeJSON(t, path, original, 0o600)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	doc := readJSONMap(t, path)
	env, ok := doc["env"].(map[string]any)
	if !ok {
		t.Fatalf("env is not an object: %#v", doc["env"])
	}
	if env["ANTHROPIC_BASE_URL"] != testEndpoint {
		t.Errorf("base url = %v, want %s", env["ANTHROPIC_BASE_URL"], testEndpoint)
	}
	if env["ANTHROPIC_API_KEY"] != "sk-original" {
		t.Errorf("api key was modified: %v", env["ANTHROPIC_API_KEY"])
	}
	if env["ANTHROPIC_MODEL"] != "claude-sonnet-4" {
		t.Errorf("model field was modified: %v", env["ANTHROPIC_MODEL"])
	}
	if doc["theme"] != "dark" {
		t.Errorf("theme was modified: %v", doc["theme"])
	}
	if doc["max_tokens"] != float64(4096) {
		t.Errorf("max_tokens was modified: %v", doc["max_tokens"])
	}

	backup, err := os.ReadFile(path + backupSuffix)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != original {
		t.Errorf("backup content mismatch:\n%s", backup)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("config permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestConnectCodex(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "config.json")
	original := `{"model":"gpt-5","base_url":"https://api.openai.com/v1"}`
	writeJSON(t, path, original, 0o644)

	if err := Connect(AgentCodex, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	doc := readJSONMap(t, path)
	if doc["base_url"] != testEndpoint {
		t.Errorf("base_url = %v, want %s", doc["base_url"], testEndpoint)
	}
	if doc["model"] != "gpt-5" {
		t.Errorf("model was modified: %v", doc["model"])
	}

	backup, err := os.ReadFile(path + backupSuffix)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != original {
		t.Errorf("backup content mismatch: %s", backup)
	}
}

func TestDisconnectRestoresOriginal(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	original := `{"env":{"ANTHROPIC_API_KEY":"sk-original"},"theme":"light"}`
	writeJSON(t, path, original, 0o600)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}

	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read restored config: %v", err)
	}
	if string(restored) != original {
		t.Errorf("restored content = %s, want %s", restored, original)
	}
	if _, err := os.Stat(path + backupSuffix); !os.IsNotExist(err) {
		t.Errorf("expected backup to be removed, err=%v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat restored config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("restored permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestDisconnectRejectsConcurrentModification(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{"ANTHROPIC_API_KEY":"sk-original"}}`, 0o644)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	edited := `{"env":{"ANTHROPIC_API_KEY":"sk-original"},"theme":"user-edited"}`
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatalf("simulate user edit: %v", err)
	}

	err := Disconnect(AgentClaudeCode, home)
	if !errors.Is(err, ErrConcurrentModification) {
		t.Fatalf("expected ErrConcurrentModification, got %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(got) != edited {
		t.Errorf("config was overwritten despite concurrent modification: %s", got)
	}
	if _, err := os.Stat(path + backupSuffix); err != nil {
		t.Errorf("backup should be kept after refused disconnect: %v", err)
	}
}

func TestConnectTwiceIsConflict(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("first Connect: %v", err)
	}
	err := Connect(AgentClaudeCode, home, "http://127.0.0.1:9999/api")
	if !errors.Is(err, ErrAlreadyConnected) {
		t.Fatalf("expected ErrAlreadyConnected, got %v", err)
	}
}

func TestConnectRejectsMITMMode(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	original := `{"env":{"ANTHROPIC_API_KEY":"sk-original"}}`
	writeJSON(t, path, original, 0o644)
	writeJSON(t, filepath.Join(home, ".seasagi", "mitm.enabled"), "1", 0o644)

	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrMITMConflict) {
		t.Fatalf("expected ErrMITMConflict, got %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(got) != original {
		t.Errorf("config changed despite MITM conflict: %s", got)
	}
}

func TestConnectNotInstalled(t *testing.T) {
	home := t.TempDir()
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected ErrNotInstalled, got %v", err)
	}
}

func TestConnectInvalidJSON(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env": not-json`, 0o644)

	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig, got %v", err)
	}
	if _, err := os.Stat(path + backupSuffix); !os.IsNotExist(err) {
		t.Errorf("backup should not be created on invalid config, err=%v", err)
	}
}

func TestDisconnectWithoutBackup(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)

	err := Disconnect(AgentClaudeCode, home)
	if !errors.Is(err, ErrBackupMissing) {
		t.Fatalf("expected ErrBackupMissing, got %v", err)
	}
}

func TestDrift(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{"ANTHROPIC_API_KEY":"sk-original"}}`, 0o644)

	drifted, err := Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift before connect: %v", err)
	}
	if drifted {
		t.Error("expected no drift before connect")
	}

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	drifted, err = Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift after connect: %v", err)
	}
	if drifted {
		t.Error("expected no drift right after connect")
	}

	writeJSON(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://api.anthropic.com"}}`, 0o644)
	drifted, err = Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift after manual change: %v", err)
	}
	if !drifted {
		t.Error("expected drift after base url changed")
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	drifted, err = Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift after delete: %v", err)
	}
	if !drifted {
		t.Error("expected drift after config deleted")
	}
}
