package prompts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// newHomeService 把 HOME 指向临时目录后创建一个干净的服务。
func newHomeService(t *testing.T) (string, *Service) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home, NewService()
}

// SavePreset 新增预置：内存状态与磁盘文件都应更新。
func TestSavePresetAddsAndPersists(t *testing.T) {
	home, svc := newHomeService(t)

	if err := svc.SavePreset(PromptPreset{Name: "p1", Content: "hello", TargetApp: "codex"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}

	presets := svc.ListPresets()
	if len(presets) != 1 || presets[0].Name != "p1" {
		t.Fatalf("unexpected in-memory presets: %#v", presets)
	}

	data, err := os.ReadFile(filepath.Join(home, ".seasagi", "prompt_presets.json"))
	if err != nil {
		t.Fatalf("read persisted file: %v", err)
	}
	var onDisk []PromptPreset
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("unmarshal persisted file: %v", err)
	}
	if len(onDisk) != 1 || onDisk[0].Content != "hello" {
		t.Fatalf("unexpected persisted presets: %#v", onDisk)
	}
}

// SavePreset 对同名同目标的预置应覆盖而非追加。
func TestSavePresetUpdatesExisting(t *testing.T) {
	_, svc := newHomeService(t)

	if err := svc.SavePreset(PromptPreset{Name: "p1", Content: "v1", TargetApp: "codex"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if err := svc.SavePreset(PromptPreset{Name: "p1", Content: "v2", TargetApp: "codex"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}

	presets := svc.ListPresets()
	if len(presets) != 1 || presets[0].Content != "v2" {
		t.Fatalf("expected updated preset, got %#v", presets)
	}
}

// 保存默认预置时应同步写入目标应用的提示词文件（syncToApp 命中分支）。
func TestSavePresetDefaultSyncsToAppFile(t *testing.T) {
	home, svc := newHomeService(t)

	if err := svc.SavePreset(PromptPreset{Name: "p1", Content: "default content", TargetApp: "claude", IsDefault: true}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(home, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("read CLAUDE.md: %v", err)
	}
	if string(got) != "default content" {
		t.Errorf("expected default content synced to CLAUDE.md, got %q", got)
	}
}

// load 遇到非法 JSON 时应保持空预置列表。
func TestLoadInvalidJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt_presets.json"), []byte("{invalid"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if got := svc.ListPresets(); len(got) != 0 {
		t.Errorf("expected no presets on invalid JSON, got %d", len(got))
	}
}

// persist 在无法创建目录时应静默失败（覆盖 MkdirAll 错误分支）。
func TestPersistMkdirError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// 用同名文件占位，使 MkdirAll(".seasagi") 失败。
	if err := os.WriteFile(filepath.Join(home, ".seasagi"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if err := svc.SavePreset(PromptPreset{Name: "p", TargetApp: "claude"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".seasagi", "prompt_presets.json")); err == nil {
		t.Error("expected persist to fail silently when directory cannot be created")
	}
}

// persist 在临时文件写入失败时应静默失败（覆盖 WriteFile 错误分支）。
func TestPersistWriteTmpError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 用目录占位，使写入临时文件失败。
	if err := os.Mkdir(filepath.Join(dir, "prompt_presets.json.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if err := svc.SavePreset(PromptPreset{Name: "p", TargetApp: "claude"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "prompt_presets.json")); err == nil {
		t.Error("expected persist to fail silently when tmp file cannot be written")
	}
}

// persist 在重命名失败时应静默失败（覆盖 Rename 错误分支）。
func TestPersistRenameError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 目标路径为非空目录，使 os.Rename 失败。
	target := filepath.Join(dir, "prompt_presets.json")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if err := svc.SavePreset(PromptPreset{Name: "p", TargetApp: "claude"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Error("expected rename to fail and leave the target directory intact")
	}
}

// ReadCurrentPrompt 支持 codex / gemini 目标。
func TestReadCurrentPromptTargets(t *testing.T) {
	home, svc := newHomeService(t)
	files := map[string]string{"codex": "AGENTS.md", "gemini": "GEMINI.md"}
	for target, fname := range files {
		content := "content-for-" + target
		if err := os.WriteFile(filepath.Join(home, fname), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := svc.ReadCurrentPrompt(target)
		if err != nil {
			t.Fatalf("ReadCurrentPrompt(%s): %v", target, err)
		}
		if got != content {
			t.Errorf("ReadCurrentPrompt(%s) = %q, want %q", target, got, content)
		}
	}
}

// ApplyPreset 对 codex / gemini 目标写入对应文件。
func TestApplyPresetTargets(t *testing.T) {
	home, svc := newHomeService(t)
	cases := map[string]string{"codex": "AGENTS.md", "gemini": "GEMINI.md"}
	for target, fname := range cases {
		name := "preset-" + target
		content := "applied-" + target
		if err := svc.SavePreset(PromptPreset{Name: name, Content: content, TargetApp: target}); err != nil {
			t.Fatalf("SavePreset(%s): %v", target, err)
		}
		if err := svc.ApplyPreset(name, target); err != nil {
			t.Fatalf("ApplyPreset(%s): %v", target, err)
		}
		data, err := os.ReadFile(filepath.Join(home, fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		if string(data) != content {
			t.Errorf("expected %q in %s, got %q", content, fname, string(data))
		}
	}
}

// 未知目标应用时 SavePreset / ApplyPreset 仍应成功（writeToAppFile 默认分支）。
func TestUnknownTargetIsNoop(t *testing.T) {
	_, svc := newHomeService(t)

	if err := svc.SavePreset(PromptPreset{Name: "p", Content: "c", TargetApp: "unknown"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if err := svc.ApplyPreset("p", "unknown"); err != nil {
		t.Fatalf("ApplyPreset: %v", err)
	}
}
