package mitm

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRulesAddRemoveEmpty covers the early-return branches of Add/Remove for empty strings.
func TestRulesAddRemoveEmpty(t *testing.T) {
	r := NewRules()
	r.Add("")
	r.Remove("")
	if r.Count() != 0 {
		t.Fatalf("空域名不应产生规则，实际 %d", r.Count())
	}
}

// TestRulesLoadEmptyStorePath covers Load's no-op branch when the store path is unset.
func TestRulesLoadEmptyStorePath(t *testing.T) {
	r := NewRulesWithBase([]string{"api.base.com"})
	if err := r.Load(); err != nil {
		t.Fatalf("未设置路径时 Load 应为空操作，实际 %v", err)
	}
}

// TestRulesLoadDirPathError covers Load's branch for a non-IsNotExist read error.
func TestRulesLoadDirPathError(t *testing.T) {
	dir := t.TempDir()
	r := NewRulesWithBase([]string{"api.base.com"})
	r.SetStorePath(dir) // points to a directory, so the read returns a non-NotExist error
	if err := r.Load(); err == nil {
		t.Fatal("读取目录应返回错误")
	}
}

// TestRulesLoadParseError covers Load's parse failure branch.
func TestRulesLoadParseError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	r := NewRulesWithBase([]string{"api.base.com"})
	r.SetStorePath(path)
	if err := r.Load(); err == nil {
		t.Fatal("非法 JSON 应返回解析错误")
	}
}

// TestRulesLoadWithEmptyEntries covers Load with empty-string entries (the v=="" branch of appendUnique).
func TestRulesLoadWithEmptyEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.json")
	payload := `{"added":["","api.custom.com"],"removed":["","api.base.com"]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	r := NewRulesWithBase([]string{"api.base.com"})
	r.SetStorePath(path)
	if err := r.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !r.Match("api.custom.com") {
		t.Error("api.custom.com 应已加入")
	}
	if r.Match("api.base.com") {
		t.Error("api.base.com 应已移除")
	}
}

// TestRulesSaveMkdirError covers Save's directory creation failure branch.
func TestRulesSaveMkdirError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	r := NewRules()
	r.SetStorePath(filepath.Join(blocker, "sub", "rules.json"))
	if err := r.Save(); err == nil {
		t.Fatal("目录创建失败应返回错误")
	}
}

// TestRulesSaveWriteError covers Save's file write failure branch.
func TestRulesSaveWriteError(t *testing.T) {
	dir := t.TempDir()
	// The path itself is a directory: MkdirAll(parent) succeeds, but WriteFile fails
	r := NewRules()
	r.SetStorePath(dir)
	if err := r.Save(); err == nil {
		t.Fatal("写入目录应返回错误")
	}
}
