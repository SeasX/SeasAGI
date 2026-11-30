package agentconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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

// TestConnectStatErrorIsPropagated 覆盖 Stat 返回非 NotExist 错误的分支。
func TestConnectStatErrorIsPropagated(t *testing.T) {
	home := t.TempDir()
	// .claude 是普通文件，stat .claude/settings.json 会返回 ENOTDIR。
	if err := os.WriteFile(filepath.Join(home, ".claude"), []byte("x"), 0o644); err != nil {
		t.Fatalf("create .claude file: %v", err)
	}
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if err == nil {
		t.Fatal("expected stat error")
	}
	if errors.Is(err, ErrNotInstalled) {
		t.Fatalf("ENOTDIR should not be reported as ErrNotInstalled: %v", err)
	}
}

// TestConnectReadError 覆盖配置文件不可读时返回错误的分支。
func TestConnectReadError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o000)
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if err == nil {
		t.Fatal("expected read error for unreadable config")
	}
}

// TestConnectNullDocument 覆盖配置内容为 null 时替换为空对象的分支。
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

// TestConnectMITMFlagInConfig 覆盖配置文件内 mitm/mitm_mode 标记触发的冲突分支。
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

// TestConnectInvalidNestedField 覆盖目标字段的父级不是对象时的错误分支。
func TestConnectInvalidNestedField(t *testing.T) {
	home := t.TempDir()
	writeJSON(t, claudeConfigPath(home), `{"env":"not-an-object"}`, 0o644)
	err := Connect(AgentClaudeCode, home, testEndpoint)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig, got %v", err)
	}
}

// TestConnectBackupWriteError 覆盖写入备份失败的分支。
func TestConnectBackupWriteError(t *testing.T) {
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

// TestConnectMetaWriteError 覆盖写入备份元数据失败的分支。
func TestConnectMetaWriteError(t *testing.T) {
	home := t.TempDir()
	path := claudeConfigPath(home)
	writeJSON(t, path, `{"env":{}}`, 0o644)
	// 预先在 meta 路径放置目录，使写入失败。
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

// TestConnectConfigWriteError 覆盖最后写回配置失败时的清理分支。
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

// TestDisconnectBackupReadError 覆盖备份路径不可读（非 NotExist）的分支。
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

// TestDisconnectMetaReadError 覆盖元数据不可读（非 NotExist）的分支。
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

// TestDisconnectCorruptMeta 覆盖元数据 JSON 损坏的分支。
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

// TestDisconnectCorruptBackup 覆盖备份内容与记录哈希不一致的分支。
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

// TestDisconnectConfigReadError 覆盖读取当前配置（非 NotExist）失败的分支。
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

// TestDisconnectRestoreError 覆盖回写原始配置失败的分支。
func TestDisconnectRestoreError(t *testing.T) {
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

// TestDisconnectZeroModeUsesDefault 覆盖备份记录的原始权限为 0 时回退 0644 的分支。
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
	if info.Mode().Perm() != 0o644 {
		t.Errorf("restored permissions = %o, want 644", info.Mode().Perm())
	}
}

func TestDriftUnsupportedAgent(t *testing.T) {
	home := t.TempDir()
	if _, err := Drift(AgentKind("unknown"), home); !errors.Is(err, ErrUnsupportedAgent) {
		t.Fatalf("expected ErrUnsupportedAgent, got %v", err)
	}
}

// TestDriftMetaReadError 覆盖读取元数据（非 NotExist）失败的分支。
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

// TestDriftMetaCorrupt 覆盖元数据 JSON 损坏的分支。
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

// TestDriftDecodeError 覆盖当前配置不是合法 JSON 时判定漂移的分支。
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

// TestDriftMissingBaseURL 覆盖配置中缺少 base url 字段时判定漂移的分支。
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

// TestDriftConfigReadError 覆盖读取当前配置（非 NotExist）失败的分支。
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

// TestDriftNonStringBaseURL 覆盖 base url 不是字符串、以及父级不是对象时判定漂移的分支。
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
