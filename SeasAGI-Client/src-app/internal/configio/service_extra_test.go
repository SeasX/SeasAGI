package configio

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// newConfigService builds a config service that persists to a temp directory, avoiding polluting the real HOME.
func newConfigService(t *testing.T, home string) *config.Service {
	t.Helper()
	return config.NewServiceWithPath(config.AppConfig{}, filepath.Join(home, "config.json"))
}

// TestNewServiceFallsBackToTmpWhenHomeUnresolved covers the fallback branch when os.UserHomeDir returns an empty string.
func TestNewServiceFallsBackToTmpWhenHomeUnresolved(t *testing.T) {
	orig := userHomeDir
	userHomeDir = func() (string, error) { return "", errors.New("home unavailable") }
	t.Cleanup(func() { userHomeDir = orig })

	s := NewService(nil)
	if s == nil {
		t.Fatal("expected non-nil service")
	}
	if s.homeDir != "/tmp" {
		t.Fatalf("homeDir = %q, want /tmp", s.homeDir)
	}
}

// TestRedactURLSecretsEdgeCases covers empty values, parse failures, and branches that need no redaction.
func TestRedactURLSecretsEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"空字符串", "", ""},
		{"仅空白", "   ", "   "},
		{"解析失败", "https://example.com/%zz", "https://example.com/%zz"},
		{"无敏感参数", "https://example.com/api?keep=1&page=2", "https://example.com/api?keep=1&page=2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactURLSecrets(tc.in); got != tc.want {
				t.Errorf("redactURLSecrets(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestExportIncludesPromptPresets covers the branch that reads prompt_presets.json during export.
func TestExportIncludesPromptPresets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	presets := []PromptExport{{Name: "p1", Content: "hello", TargetApp: "claude", IsDefault: true}}
	raw, err := json.Marshal(presets)
	if err != nil {
		t.Fatalf("marshal presets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt_presets.json"), raw, 0o644); err != nil {
		t.Fatalf("write presets: %v", err)
	}

	out, err := NewService(newConfigService(t, home)).Export()
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	var data ExportData
	if err := json.Unmarshal(out, &data); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if len(data.PromptPresets) != 1 {
		t.Fatalf("expected 1 prompt preset, got %d", len(data.PromptPresets))
	}
	if data.PromptPresets[0].Name != "p1" || data.PromptPresets[0].Content != "hello" {
		t.Errorf("unexpected prompt preset: %+v", data.PromptPresets[0])
	}
}

// TestImportSavesChannelsAndDefaultModel covers channel saving, skipping empty ChannelID, and the default model write branch.
func TestImportSavesChannelsAndDefaultModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	cfgSvc := newConfigService(t, home)
	data := ExportData{
		Version: "1.0",
		AppConfig: config.AppConfig{
			DefaultModel:     "gpt-4o",
			DefaultChannelID: "ch_valid",
			RoutingStrategy:  "priority",
			StickyChannelUse: 3,
		},
		Channels: []config.Channel{
			{ChannelID: ""}, // a missing ChannelID should be skipped
			{ChannelID: "ch_valid", BaseURL: "https://api.example.com", DisplayName: "valid"},
		},
		PromptPresets: []PromptExport{{Name: "p1", Content: "x", TargetApp: "claude"}},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal import data: %v", err)
	}
	if err := NewService(cfgSvc).Import(raw); err != nil {
		t.Fatalf("Import: %v", err)
	}

	if got := cfgSvc.GetConfig().DefaultModel; got != "gpt-4o" {
		t.Errorf("DefaultModel = %q, want gpt-4o", got)
	}
	channels, err := cfgSvc.ListChannels()
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	found := false
	for _, ch := range channels {
		if ch.ChannelID == "ch_valid" {
			found = true
		}
	}
	if !found {
		t.Fatalf("导入后应包含 ch_valid，实际 %+v", channels)
	}
	if _, err := os.Stat(filepath.Join(home, ".seasagi", "prompt_presets.json")); err != nil {
		t.Fatalf("prompt_presets.json 应被写入: %v", err)
	}
}

// TestImportChannelSaveError covers the branch where channel validation failure makes Import return an error.
func TestImportChannelSaveError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	data := ExportData{
		Version:  "1.0",
		Channels: []config.Channel{{ChannelID: "ch_bad", BaseURL: "http://insecure.example.com"}},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal import data: %v", err)
	}

	err = NewService(newConfigService(t, home)).Import(raw)
	if err == nil {
		t.Fatal("expected error for invalid channel base URL")
	}
	if !strings.Contains(err.Error(), "save channel ch_bad") {
		t.Fatalf("error = %v, want contains %q", err, "save channel ch_bad")
	}
}

// TestImportMCPWriteErrorWhenSeasagiPathIsFile covers the branch where MkdirAll fails inside writePrivateFileAtomic.
func TestImportMCPWriteErrorWhenSeasagiPathIsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	// Make .seasagi a regular file so MkdirAll fails because the path is already occupied by a file.
	if err := os.WriteFile(filepath.Join(home, ".seasagi"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write .seasagi: %v", err)
	}

	data := ExportData{
		Version:    "1.0",
		MCPServers: []MCPServerExport{{Name: "srv", Command: "node", Transport: "stdio"}},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal import data: %v", err)
	}

	err = NewService(newConfigService(t, home)).Import(raw)
	if err == nil {
		t.Fatal("expected error when .seasagi is a file")
	}
	if !strings.Contains(err.Error(), "write mcp servers") {
		t.Fatalf("error = %v, want contains %q", err, "write mcp servers")
	}
}

// TestImportPromptWriteErrorWhenTargetIsDirectory covers the branch where renaming prompt_presets.json fails.
func TestImportPromptWriteErrorWhenTargetIsDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	// rename fails when the target path is already a non-empty directory.
	if err := os.MkdirAll(filepath.Join(home, ".seasagi", "prompt_presets.json"), 0o755); err != nil {
		t.Fatalf("mkdir prompt target: %v", err)
	}

	data := ExportData{
		Version:       "1.0",
		PromptPresets: []PromptExport{{Name: "p1", Content: "x", TargetApp: "claude"}},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal import data: %v", err)
	}

	err = NewService(newConfigService(t, home)).Import(raw)
	if err == nil {
		t.Fatal("expected error when prompt target is a directory")
	}
	if !strings.Contains(err.Error(), "write prompt presets") {
		t.Fatalf("error = %v, want contains %q", err, "write prompt presets")
	}
}

// TestWritePrivateFileAtomicCreateTempError covers the branch where creating the temp file fails.
func TestWritePrivateFileAtomicCreateTempError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 会绕过目录写权限限制")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".seasagi")
	if err := os.MkdirAll(dir, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := writePrivateFileAtomic(filepath.Join(dir, "x.json"), []byte("{}")); err == nil {
		t.Fatal("expected error when dir is not writable")
	}
}
