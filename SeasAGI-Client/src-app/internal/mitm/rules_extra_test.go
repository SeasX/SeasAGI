package mitm

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRulesAddRemoveEmpty 覆盖 Add/Remove 对空字符串的早返回分支。
func TestRulesAddRemoveEmpty(t *testing.T) {
	r := NewRules()
	r.Add("")
	r.Remove("")
	if r.Count() != 0 {
		t.Fatalf("空域名不应产生规则，实际 %d", r.Count())
	}
}

// TestRulesLoadEmptyStorePath 覆盖 Load 在未设置存储路径时的空操作分支。
func TestRulesLoadEmptyStorePath(t *testing.T) {
	r := NewRulesWithBase([]string{"api.base.com"})
	if err := r.Load(); err != nil {
		t.Fatalf("未设置路径时 Load 应为空操作，实际 %v", err)
	}
}

// TestRulesLoadDirPathError 覆盖 Load 读取非 IsNotExist 错误的分支。
func TestRulesLoadDirPathError(t *testing.T) {
	dir := t.TempDir()
	r := NewRulesWithBase([]string{"api.base.com"})
	r.SetStorePath(dir) // 指向目录，读取会报非 NotExist 错误
	if err := r.Load(); err == nil {
		t.Fatal("读取目录应返回错误")
	}
}

// TestRulesLoadParseError 覆盖 Load 解析失败分支。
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

// TestRulesLoadWithEmptyEntries 覆盖 Load 中含空字符串条目（appendUnique 的 v=="" 分支）。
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

// TestRulesSaveMkdirError 覆盖 Save 创建目录失败分支。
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

// TestRulesSaveWriteError 覆盖 Save 写文件失败分支。
func TestRulesSaveWriteError(t *testing.T) {
	dir := t.TempDir()
	// 路径本身是目录：MkdirAll(父目录) 成功，WriteFile 失败
	r := NewRules()
	r.SetStorePath(dir)
	if err := r.Save(); err == nil {
		t.Fatal("写入目录应返回错误")
	}
}
