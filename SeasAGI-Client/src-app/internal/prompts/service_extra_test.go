package prompts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// newHomeService points HOME to a temp directory and then creates a clean service.
func newHomeService(t *testing.T) (string, *Service) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	return home, NewService()
}

// SavePreset adding a preset: both the in-memory state and the on-disk file should be updated.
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

// SavePreset should overwrite rather than append a preset with the same name and target.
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

// Saving the default preset should synchronously write the target app's prompt file (the syncToApp hit branch).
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

// When load encounters invalid JSON, it should keep the preset list empty.
func TestLoadInvalidJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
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

// persist should fail silently when the directory cannot be created (covers the MkdirAll error branch).
func TestPersistMkdirError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	// Occupy .seasagi with a file of the same name so MkdirAll(".seasagi") fails.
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

// persist should fail silently when writing the temp file fails (covers the WriteFile error branch).
func TestPersistWriteTmpError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Occupy the path with a directory so writing the temp file fails.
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

// persist should fail silently when rename fails (covers the Rename error branch).
func TestPersistRenameError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The target path is a non-empty directory, so os.Rename fails.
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

// ReadCurrentPrompt supports the codex / gemini targets.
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

// ApplyPreset writes to the corresponding file for the codex / gemini targets.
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

// SavePreset / ApplyPreset should still succeed for an unknown target app (the writeToAppFile default branch).
func TestUnknownTargetIsNoop(t *testing.T) {
	_, svc := newHomeService(t)

	if err := svc.SavePreset(PromptPreset{Name: "p", Content: "c", TargetApp: "unknown"}); err != nil {
		t.Fatalf("SavePreset: %v", err)
	}
	if err := svc.ApplyPreset("p", "unknown"); err != nil {
		t.Fatalf("ApplyPreset: %v", err)
	}
}
