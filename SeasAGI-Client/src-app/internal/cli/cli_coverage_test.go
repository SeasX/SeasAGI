package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLILoadCodexWSConfigEnv 覆盖从环境变量加载配置的分支。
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

	// 环境变量为空时保留默认值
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

// TestCLIGenerateCodexWSConfigErrors 覆盖生成配置的各类错误分支。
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

	// CODEX_HOME 是已存在的文件 → MkdirAll 失败
	filePath := filepath.Join(t.TempDir(), "codex-home-file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败: %v", err)
	}
	homeIsFile := base
	homeIsFile.CodexHome = filePath
	if _, err := GenerateCodexWSConfig(homeIsFile); err == nil {
		t.Fatal("CODEX_HOME 为文件时应返回错误")
	}

	// config.toml 是目录 → OpenFile 失败
	homeWithDirConfig := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homeWithDirConfig, "config.toml"), 0o700); err != nil {
		t.Fatalf("准备 config.toml 目录失败: %v", err)
	}
	cfgIsDir := base
	cfgIsDir.CodexHome = homeWithDirConfig
	if _, err := GenerateCodexWSConfig(cfgIsDir); err == nil {
		t.Fatal("config.toml 为目录时应返回错误")
	}

	// env.sh 是目录 → 写 env.sh 失败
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

// TestCLIValidateCodexWSConfigAllFields 覆盖每个必填字段及 provider 前缀校验。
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

// TestCLISetupConfigErrors 覆盖创建目录失败与写入配置失败的路径。
func TestCLISetupConfigErrors(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	// ~/.claude 是文件 → MkdirAll 失败
	if err := os.WriteFile(filepath.Join(tmpDir, ".claude"), []byte("x"), 0o600); err != nil {
		t.Fatalf("准备 .claude 文件失败: %v", err)
	}
	if err := SetupConfig("claude-code", "http://127.0.0.1:4318", "test-key"); err == nil {
		t.Fatal(".claude 为文件时应返回错误")
	}

	// ~/.cursor/settings.json 是目录 → 写入失败
	if err := os.MkdirAll(filepath.Join(tmpDir, ".cursor", "settings.json"), 0o700); err != nil {
		t.Fatalf("准备 settings.json 目录失败: %v", err)
	}
	if err := SetupConfig("cursor", "http://127.0.0.1:4318", "test-key"); err == nil {
		t.Fatal("settings.json 为目录时应返回错误")
	}
}

// TestCLISetupConfigInvalidExisting 覆盖已有配置不是合法 JSON 时跳过合并、直接覆盖的分支。
func TestCLISetupConfigInvalidExisting(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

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

// TestCLIGetToolConfigPathUnknown 覆盖未知工具查询路径。
func TestCLIGetToolConfigPathUnknown(t *testing.T) {
	if _, err := GetToolConfigPath("nope"); err == nil {
		t.Fatal("未知工具应返回错误")
	}
}

// TestCLIPlatformSupported 覆盖平台判断。
func TestCLIPlatformSupported(t *testing.T) {
	if !PlatformSupported() {
		t.Fatal("darwin/linux/windows 之一应判定为支持")
	}
}
