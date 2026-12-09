package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLILoadCodexWSConfigEnv covers the branch of loading config from environment variables.
func TestCLILoadCodexWSConfigEnv(t *testing.T) {
	t.Setenv("OMNIROUTE_WS_BASE", "http://env.example/v1")
	t.Setenv("OMNIROUTE_WS_MODEL", "codex/gpt-9")
	t.Setenv("CODEX_WS_HOME", "/tmp/codex-home-env")
	t.Setenv("OMNIROUTE_LOCAL_KEY", "env-key")

	config := LoadCodexWSConfig()
	if config.BaseURL != "http://env.example/v1" {
		t.Fatalf("BaseURL 应来自环境变量，实际 %s", config.BaseURL)
	}
	if config.Model != "gpt-9" {
		t.Fatalf("Model 应剥离 provider 前缀，实际 %s", config.Model)
	}
	if config.CodexHome != "/tmp/codex-home-env" {
		t.Fatalf("CodexHome 应来自环境变量，实际 %s", config.CodexHome)
	}
	if config.APIKey != "env-key" {
		t.Fatalf("APIKey 应来自环境变量，实际 %s", config.APIKey)
	}

	// Keep the default value when the environment variable is empty
	t.Setenv("OMNIROUTE_WS_BASE", "")
	t.Setenv("OMNIROUTE_WS_MODEL", "")
	t.Setenv("CODEX_WS_HOME", "")
	t.Setenv("OMNIROUTE_LOCAL_KEY", "")

	defaults := LoadCodexWSConfig()
	def := DefaultCodexWSConfig()
	if defaults.BaseURL != def.BaseURL || defaults.Model != def.Model ||
		defaults.CodexHome != def.CodexHome || defaults.APIKey != def.APIKey {
		t.Fatalf("空环境变量应保留默认值，实际 %+v", defaults)
	}
}

// TestCLIGenerateCodexWSConfigErrors covers the various error branches of generating config.
func TestCLIGenerateCodexWSConfigErrors(t *testing.T) {
	base := CodexWSConfig{
		BaseURL:       "http://localhost:3000/v1",
		Model:         "gpt-4",
		ProviderName:  "test",
		APIKeyEnvName: "KEY",
		CodexHome:     t.TempDir(),
		TrustDir:      t.TempDir(),
	}

	emptyBase := base
	emptyBase.BaseURL = ""
	if _, err := GenerateCodexWSConfig(emptyBase); err == nil {
		t.Fatal("空 base URL 应返回错误")
	}

	emptyModel := base
	emptyModel.Model = ""
	if _, err := GenerateCodexWSConfig(emptyModel); err == nil {
		t.Fatal("空 model 应返回错误")
	}

	emptyHome := base
	emptyHome.CodexHome = ""
	if _, err := GenerateCodexWSConfig(emptyHome); err == nil {
		t.Fatal("空 CODEX_HOME 应返回错误")
	}

	// CODEX_HOME is an existing file -> MkdirAll fails
	filePath := filepath.Join(t.TempDir(), "codex-home-file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	homeIsFile := base
	homeIsFile.CodexHome = filePath
	if _, err := GenerateCodexWSConfig(homeIsFile); err == nil {
		t.Fatal("CODEX_HOME 为文件时应返回错误")
	}

	// config.toml is a directory -> OpenFile fails
	homeWithDirConfig := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeWithDirConfig, "config.toml"), 0o700); err != nil {
		t.Fatalf("准备 config.toml 目录失败: %v", err)
	}
	cfgIsDir := base
	cfgIsDir.CodexHome = homeWithDirConfig
	if _, err := GenerateCodexWSConfig(cfgIsDir); err == nil {
		t.Fatal("config.toml 为目录时应返回错误")
	}

	// env.sh is a directory -> writing env.sh fails
	homeWithDirEnv := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeWithDirEnv, "env.sh"), 0o700); err != nil {
		t.Fatalf("准备 env.sh 目录失败: %v", err)
	}
	envIsDir := base
	envIsDir.CodexHome = homeWithDirEnv
	if _, err := GenerateCodexWSConfig(envIsDir); err == nil {
		t.Fatal("env.sh 为目录时应返回错误")
	}
}

// TestCLIValidateCodexWSConfigAllFields covers each required field and the provider prefix validation.
func TestCLIValidateCodexWSConfigAllFields(t *testing.T) {
	valid := CodexWSConfig{
		BaseURL:       "http://localhost:3000/v1",
		Model:         "gpt-4",
		ProviderName:  "test",
		APIKeyEnvName: "KEY",
		CodexHome:     "/tmp/codex",
	}
	if err := ValidateCodexWSConfig(valid); err != nil {
		t.Fatalf("合法配置应通过: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*CodexWSConfig)
	}{
		{"空 BaseURL", func(c *CodexWSConfig) { c.BaseURL = "" }},
		{"空 Model", func(c *CodexWSConfig) { c.Model = "" }},
		{"空 ProviderName", func(c *CodexWSConfig) { c.ProviderName = "" }},
		{"空 APIKeyEnvName", func(c *CodexWSConfig) { c.APIKeyEnvName = "" }},
		{"空 CodexHome", func(c *CodexWSConfig) { c.CodexHome = "" }},
		{"Model 含前缀", func(c *CodexWSConfig) { c.Model = "codex/gpt-4" }},
	}
	for _, tc := range cases {
		cfg := valid
		tc.mutate(&cfg)
		if err := ValidateCodexWSConfig(cfg); err == nil {
			t.Fatalf("%s 应验证失败", tc.name)
		}
	}
}

// TestCLISetupConfigErrors covers the paths of directory creation failure and config write failure.
func TestCLISetupConfigErrors(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	// ~/.claude is a file -> MkdirAll fails
	if err := os.WriteFile(filepath.Join(tmpDir, ".claude"), []byte("x"), 0o600); err != nil {
		t.Fatalf("准备 .claude 文件失败: %v", err)
	}
	if err := SetupConfig("claude-code", "http://127.0.0.1:4318", "test-key"); err == nil {
		t.Fatal(".claude 为文件时应返回错误")
	}

	// ~/.cursor/settings.json is a directory -> write fails
	if err := os.MkdirAll(filepath.Join(tmpDir, ".cursor", "settings.json"), 0o700); err != nil {
		t.Fatalf("准备 settings.json 目录失败: %v", err)
	}
	if err := SetupConfig("cursor", "http://127.0.0.1:4318", "test-key"); err == nil {
		t.Fatal("settings.json 为目录时应返回错误")
	}
}

// TestCLISetupConfigInvalidExisting covers the branch that skips merging and overwrites directly when the existing config is not valid JSON.
func TestCLISetupConfigInvalidExisting(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	configPath := filepath.Join(tmpDir, ".windsurf", "settings.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("准备目录失败: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("准备坏配置失败: %v", err)
	}

	if err := SetupConfig("windsurf", "http://gw.local", "k1"); err != nil {
		t.Fatalf("SetupConfig 失败: %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("配置应为合法 JSON: %v", err)
	}
	if config["api_base_url"] != "http://gw.local/v1" {
		t.Fatalf("api_base_url 不匹配: %v", config["api_base_url"])
	}
	if !strings.Contains(string(data), "api_key") {
		t.Fatal("配置应包含 api_key")
	}
}

// TestCLIGetToolConfigPathUnknown covers querying the path of an unknown tool.
func TestCLIGetToolConfigPathUnknown(t *testing.T) {
	if _, err := GetToolConfigPath("nope"); err == nil {
		t.Fatal("未知工具应返回错误")
	}
}

// TestCLIPlatformSupported covers platform detection.
func TestCLIPlatformSupported(t *testing.T) {
	if !PlatformSupported() {
		t.Fatal("darwin/linux/windows 之一应判定为支持")
	}
}
