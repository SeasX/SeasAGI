package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNewServiceLoadsExistingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	path := filepath.Join(home, ".seasagi", "mcp_servers.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	content := `[{"name":"loaded","command":"node","enabled":true,"apps":["claude"]}]`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	svc := NewService()
	servers := svc.ListServers()
	if len(servers) != 1 || servers[0].Name != "loaded" {
		t.Fatalf("应加载已有配置，实际 %+v", servers)
	}
}

func TestNewServiceIgnoresCorruptConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	path := filepath.Join(home, ".seasagi", "mcp_servers.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	svc := NewService()
	if got := svc.ListServers(); len(got) != 0 {
		t.Fatalf("损坏配置应被忽略，实际 %+v", got)
	}
}

func TestValidateServerTarget(t *testing.T) {
	cases := []struct {
		name    string
		server  MCPServer
		wantErr bool
	}{
		{"stdio transport", MCPServer{Transport: "stdio", Command: "node"}, false},
		{"empty transport with command", MCPServer{Command: "node"}, false},
		{"missing url", MCPServer{Name: "x", Transport: "http"}, true},
		{"malformed url", MCPServer{Name: "x", URL: "http://[::1"}, true},
		{"non-http scheme", MCPServer{Name: "x", URL: "ftp://example.com"}, true},
		{"cloud metadata", MCPServer{Name: "x", URL: "http://metadata.google.internal"}, true},
		{"cloud metadata trailing dot", MCPServer{Name: "x", URL: "http://metadata.google.internal."}, true},
		{"link-local unicast", MCPServer{Name: "x", URL: "http://169.254.1.1"}, true},
		{"unspecified", MCPServer{Name: "x", URL: "http://0.0.0.0"}, true},
		{"loopback allowed", MCPServer{Name: "x", URL: "http://127.0.0.1:8484"}, false},
		{"localhost allowed", MCPServer{Name: "x", URL: "https://localhost:8484"}, false},
	}
	for _, c := range cases {
		err := validateServerTarget(c.server)
		if c.wantErr && err == nil {
			t.Errorf("%s: 期望错误，实际 nil", c.name)
		}
		if !c.wantErr && err != nil {
			t.Errorf("%s: 不应报错，实际 %v", c.name, err)
		}
	}
}

func TestSaveServerRejectsInvalidTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	svc := NewService()
	err := svc.SaveServer(MCPServer{Name: "bad", Transport: "http"})
	if err == nil {
		t.Fatal("缺少 URL 的 http server 应被拒绝")
	}
	if len(svc.ListServers()) != 0 {
		t.Fatal("非法 server 不应被保存")
	}
}

func TestWriteClaudeConfigMergesArgsEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"mcpServers":{"keep":{"command":"keep"}},"other":1}`), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	svc := &Service{}
	servers := []MCPServer{{
		Name:    "s1",
		Command: "node",
		Args:    []string{"server.js"},
		Env:     map[string]string{"API_KEY": "sk-test"},
	}}
	if err := svc.writeClaudeConfig(path, servers); err != nil {
		t.Fatalf("writeClaudeConfig: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var config map[string]interface{}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	mcpServers, ok := config["mcpServers"].(map[string]interface{})
	if !ok {
		t.Fatalf("mcpServers 缺失: %v", config)
	}
	if _, ok := mcpServers["keep"]; !ok {
		t.Fatal("应保留已有 mcpServers 条目")
	}
	entry, ok := mcpServers["s1"].(map[string]interface{})
	if !ok {
		t.Fatalf("s1 未写入: %v", mcpServers)
	}
	if entry["command"] != "node" {
		t.Fatalf("command 不符: %v", entry["command"])
	}
	if _, ok := entry["args"]; !ok {
		t.Fatal("args 应被写入")
	}
	if _, ok := entry["env"]; !ok {
		t.Fatal("env 应被写入")
	}
}

func TestWriteClaudeConfigResetsInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	svc := &Service{}
	if err := svc.writeClaudeConfig(path, []MCPServer{{Name: "s1", Command: "node"}}); err != nil {
		t.Fatalf("writeClaudeConfig: %v", err)
	}

	var config map[string]interface{}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("输出应为合法 JSON: %v", err)
	}
	if _, ok := config["mcpServers"].(map[string]interface{})["s1"]; !ok {
		t.Fatal("应写入 s1 条目")
	}
}

func TestWriteClaudeConfigMkdirError(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("create blocker: %v", err)
	}

	svc := &Service{}
	err := svc.writeClaudeConfig(filepath.Join(blocker, "settings.json"), nil)
	if err == nil {
		t.Fatal("父目录为普通文件时应返回错误")
	}
}

func TestWriteClaudeConfigWriteError(t *testing.T) {
	dir := t.TempDir()
	svc := &Service{}
	if err := svc.writeClaudeConfig(dir, []MCPServer{{Name: "s1", Command: "node"}}); err == nil {
		t.Fatal("目标为目录时应返回写入错误")
	}
}
