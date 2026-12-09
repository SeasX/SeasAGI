package agentconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConnectUnsupportedAgent(t *testing.T) {
	home := t.TempDir()
	err := Connect(AgentKind("unknown"), home, testEndpoint)
	if !errors.Is(err, ErrUnsupportedAgent) {
		t.Fatalf("expected ErrUnsupportedAgent, got %v", err)
	}
}

func TestConnectEmptyEndpoint(t *testing.T) {
	home := t.TempDir()
	writeJSON(t, claudeConfigPath(home), `{"env":{}}`, 0o644)
	err := Connect(AgentClaudeCode, home, "")
	if !errors.Is(err, ErrInvalidEndpoint) {
		t.Fatalf("expected ErrInvalidEndpoint, got %v", err)
	}
}

func TestConnectConfigIsDirectory(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(claudeConfigPath(home), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("expected ErrNotInstalled for a directory, got %v", err)
	}
}

// TestConnectStatErrorIsPropagated covers the branch where Stat returns a non-NotExist error.
func TestConnectStatErrorIsPropagated(t *testing.T) {
	home := t.TempDir()
	// .claude is a regular file, so stat .claude/settings.json returns ENOTDIR.
	if err := os.WriteFile(filepath.Join(home, ".claude"), []byte("x"), 0o644); err != nil {
		t.Fatalf("create .claude file: %v", err)
	}
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if err == nil {
		t.Fatal("expected stat error")
	}
	if runtime.GOOS != "windows" && errors.Is(err, ErrNotInstalled) {
		// Windows reports a path under a regular file as not-found, so the
		// ENOTDIR distinction this asserts does not exist there.
		t.Fatalf("ENOTDIR should not be reported as ErrNotInstalled: %v", err)
	}
}

// TestConnectReadError covers the branch that returns an error when the config file is unreadable.
func TestConnectReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o000)
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if err == nil {
		t.Fatal("expected read error for unreadable config")
	}
}

// TestConnectNullDocument covers the branch that replaces an empty object when the config content is null.
func TestConnectNullDocument(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, "null", 0o644)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	doc := readJSONMap(t, path)
	env, ok := doc["env"].(map[string]any)
	if !ok || env["ANTHROPIC_BASE_URL"] != testEndpoint {
		t.Fatalf("expected env.ANTHROPIC_BASE_URL set, got %#v", doc)
	}
}

// TestConnectMITMFlagInConfig covers the conflict branch triggered by the mitm/mitm_mode flag inside the config file.
func TestConnectMITMFlagInConfig(t *testing.T) {
	for _, content := range []string{`{"mitm":true,"env":{}}`, `{"mitm_mode":true,"env":{}}`} {
		home := t.TempDir()
		path := claudeConfigPath(home)
		writeJSON(t, path, content, 0o644)
		if err := Connect(AgentClaudeCode, home, testEndpoint); !errors.Is(err, ErrMITMConflict) {
			t.Fatalf("content %s: expected ErrMITMConflict, got %v", content, err)
		}
	}
}

// TestConnectInvalidNestedField covers the error branch when the parent of the target field is not an object.
func TestConnectInvalidNestedField(t *testing.T) {
	home := t.TempDir()
	writeJSON(t, claudeConfigPath(home), `{"env":"not-an-object"}`, 0o644)
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig, got %v", err)
	}
}

// TestConnectBackupWriteError covers the branch where writing the backup fails.
func TestConnectBackupWriteError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)

	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := Connect(AgentClaudeCode, home, testEndpoint); err == nil {
		t.Fatal("expected backup write error")
	}
}

// TestConnectMetaWriteError covers the branch where writing the backup metadata fails.
func TestConnectMetaWriteError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	// Pre-place a directory at the meta path so the write fails.
	if err := os.MkdirAll(path+backupSuffix+metaSuffix, 0o755); err != nil {
		t.Fatalf("mkdir meta: %v", err)
	}

	if err := Connect(AgentClaudeCode, home, testEndpoint); err == nil {
		t.Fatal("expected metadata write error")
	}
	if _, err := os.Stat(path + backupSuffix); !os.IsNotExist(err) {
		t.Errorf("备份应在失败时被清理, err=%v", err)
	}
}

// TestConnectConfigWriteError covers the cleanup branch when the final write-back of the config fails.
func TestConnectConfigWriteError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o444)

	if err := Connect(AgentClaudeCode, home, testEndpoint); err == nil {
		t.Fatal("expected config write error for read-only file")
	}
	if _, err := os.Stat(path + backupSuffix); !os.IsNotExist(err) {
		t.Errorf("备份应在失败时被清理, err=%v", err)
	}
	if _, err := os.Stat(path + backupSuffix + metaSuffix); !os.IsNotExist(err) {
		t.Errorf("元数据应在失败时被清理, err=%v", err)
	}
}

func TestDisconnectUnsupportedAgent(t *testing.T) {
	home := t.TempDir()
	if err := Disconnect(AgentKind("unknown"), home); !errors.Is(err, ErrUnsupportedAgent) {
		t.Fatalf("expected ErrUnsupportedAgent, got %v", err)
	}
}

// TestDisconnectBackupReadError covers the branch where the backup path is unreadable (non-NotExist).
func TestDisconnectBackupReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := os.MkdirAll(path+backupSuffix, 0o755); err != nil {
		t.Fatalf("mkdir backup: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); err == nil {
		t.Fatal("expected backup read error")
	}
}

// TestDisconnectMetaReadError covers the branch where the metadata is unreadable (non-NotExist).
func TestDisconnectMetaReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := os.WriteFile(path+backupSuffix, []byte(`{"env":{}}`), 0o600); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	if err := os.MkdirAll(path+backupSuffix+metaSuffix, 0o755); err != nil {
		t.Fatalf("mkdir meta: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); err == nil {
		t.Fatal("expected metadata read error")
	}
}

// TestDisconnectCorruptMeta covers the branch where the metadata JSON is corrupted.
func TestDisconnectCorruptMeta(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := os.WriteFile(path+backupSuffix+metaSuffix, []byte("not-json"), 0o600); err != nil {
		t.Fatalf("corrupt meta: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); !errors.Is(err, ErrBackupMissing) {
		t.Fatalf("expected ErrBackupMissing, got %v", err)
	}
}

// TestDisconnectCorruptBackup covers the branch where the backup content does not match the recorded hash.
func TestDisconnectCorruptBackup(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := os.WriteFile(path+backupSuffix, []byte("tampered"), 0o600); err != nil {
		t.Fatalf("tamper backup: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); !errors.Is(err, ErrBackupCorrupted) {
		t.Fatalf("expected ErrBackupCorrupted, got %v", err)
	}
}

// TestDisconnectConfigReadError covers the branch where reading the current config (non-NotExist) fails.
func TestDisconnectConfigReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	if err := Disconnect(AgentClaudeCode, home); err == nil {
		t.Fatal("expected read error for config directory")
	}
}

// TestDisconnectRestoreError covers the branch where writing back the original config fails.
func TestDisconnectRestoreError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := Disconnect(AgentClaudeCode, home); err == nil {
		t.Fatal("expected restore error in read-only directory")
	}
}

// TestDisconnectZeroModeUsesDefault covers the branch that falls back to 0644 when the recorded original permission of the backup is 0.
func TestDisconnectZeroModeUsesDefault(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	metaPath := path + backupSuffix + metaSuffix
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read meta: %v", err)
	}
	var meta map[string]interface{}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	meta["original_mode"] = 0
	updated, _ := json.Marshal(meta)
	if err := os.WriteFile(metaPath, updated, 0o600); err != nil {
		t.Fatalf("write meta: %v", err)
	}

	if err := Disconnect(AgentClaudeCode, home); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Errorf("restored permissions = %o, want 644", info.Mode().Perm())
	}
}

func TestDriftUnsupportedAgent(t *testing.T) {
	home := t.TempDir()
	if _, err := Drift(AgentKind("unknown"), home); !errors.Is(err, ErrUnsupportedAgent) {
		t.Fatalf("expected ErrUnsupportedAgent, got %v", err)
	}
}

// TestDriftMetaReadError covers the branch where reading the metadata (non-NotExist) fails.
func TestDriftMetaReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := os.MkdirAll(path+backupSuffix+metaSuffix, 0o755); err != nil {
		t.Fatalf("mkdir meta: %v", err)
	}
	if _, err := Drift(AgentClaudeCode, home); err == nil {
		t.Fatal("expected metadata read error")
	}
}

// TestDriftMetaCorrupt covers the branch where the metadata JSON is corrupted.
func TestDriftMetaCorrupt(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := os.WriteFile(path+backupSuffix+metaSuffix, []byte("not-json"), 0o600); err != nil {
		t.Fatalf("write meta: %v", err)
	}
	if _, err := Drift(AgentClaudeCode, home); err == nil {
		t.Fatal("expected metadata unmarshal error")
	}
}

// TestDriftDecodeError covers the branch that judges drift when the current config is not valid JSON.
func TestDriftDecodeError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	writeJSON(t, path, "not-json", 0o644)
	drifted, err := Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift: %v", err)
	}
	if !drifted {
		t.Fatal("invalid JSON should be reported as drift")
	}
}

// TestDriftMissingBaseURL covers the branch that judges drift when the base url field is missing from the config.
func TestDriftMissingBaseURL(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	writeJSON(t, path, `{"env":{}}`, 0o644)
	drifted, err := Drift(AgentClaudeCode, home)
	if err != nil {
		t.Fatalf("Drift: %v", err)
	}
	if !drifted {
		t.Fatal("missing base url should be reported as drift")
	}
}

// TestDriftConfigReadError covers the branch where reading the current config (non-NotExist) fails.
func TestDriftConfigReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove config: %v", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	if _, err := Drift(AgentClaudeCode, home); err == nil {
		t.Fatal("expected read error for config directory")
	}
}

// TestDriftNonStringBaseURL covers the branches that judge drift when base url is not a string and when the parent is not an object.
func TestDriftNonStringBaseURL(t *testing.T) {
	cases := []string{
		`{"env":{"ANTHROPIC_BASE_URL":123}}`,
		`{"env":"not-an-object"}`,
	}
	for _, content := range cases {
		home := t.TempDir()
		path := claudeConfigPath(home)
		writeJSON(t, path, `{"env":{}}`, 0o644)
		if err := Connect(AgentClaudeCode, home, testEndpoint); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		writeJSON(t, path, content, 0o644)
		drifted, err := Drift(AgentClaudeCode, home)
		if err != nil {
			t.Fatalf("Drift(%s): %v", content, err)
		}
		if !drifted {
			t.Fatalf("content %s should be reported as drift", content)
		}
	}
}
