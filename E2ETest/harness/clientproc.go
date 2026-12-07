package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// ClientEnv is one run environment for the client headless gateway:
// the config file under an isolated HOME, a random local access token, and a private gateway port.
type ClientEnv struct {
	Root       string
	GatewayURL string
	ControlURL string
	Token      string
	Env        []string
}

// NewClientEnv builds the client run environment and writes an isolated config:
// a single OpenAI-compatible channel pointing at the fake upstream, model gpt-4o-mini, RTK/Caveman disabled, so forwarding semantics are assertable.
func NewClientEnv(t *testing.T, upstreamURL string) *ClientEnv {
	t.Helper()
	return NewClientEnvWithConfig(t, nil, []map[string]any{
		ClientChannel("e2e_client_upstream", upstreamURL, "gpt-4o-mini"),
	})
}

// ClientChannel builds an OpenAI-compatible client-local channel (reused by combo and multi-channel cases).
func ClientChannel(channelID, baseURL, model string) map[string]any {
	return map[string]any{
		"channel_id":               channelID,
		"channel_type":             "custom",
		"provider_type":            "openai",
		"display_name":             channelID,
		"base_url":                 baseURL,
		"enabled":                  true,
		"health_status":            "healthy",
		"provider_specific_config": map[string]string{},
		"models":                   []string{model},
		"weight":                   1,
	}
}

// NewClientEnvWithConfig builds the client run environment:
// extra overrides default config fields (such as rate_limit / security / model_combos), and channels is the local channel list.
func NewClientEnvWithConfig(t *testing.T, extra map[string]any, channels []map[string]any) *ClientEnv {
	t.Helper()
	root := t.TempDir()
	portStr := freePort(t)
	controlPort := freePort(t)
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("NewClientEnv: 端口解析失败: %v", err)
	}
	token := randomHex()

	cfgDir := filepath.Join(root, "Library", "Application Support", "SeasAGI")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("NewClientEnv: 创建配置目录: %v", err)
	}

	cfg := map[string]any{
		"listen_port":        port,
		"routing_strategy":   "fallback",
		"sticky_channel_use": 2,
		"rtk_enabled":        false,
		"caveman_enabled":    false,
		"analytics_enabled":  false,
		"auto_update":        false,
		"log_retention_days": 1,
	}
	for k, v := range extra {
		cfg[k] = v
	}
	state := map[string]any{
		"config":   cfg,
		"channels": channels,
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatalf("NewClientEnv: 序列化配置: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatalf("NewClientEnv: 写入 %s: %v", cfgPath, err)
	}

	return &ClientEnv{
		Root:       root,
		GatewayURL: "http://127.0.0.1:" + portStr,
		ControlURL: "http://127.0.0.1:" + controlPort,
		Token:      token,
		Env: []string{
			"SEASAGI_HEADLESS=1",
			"SEASAGI_HEADLESS_TOKEN=" + token,
			"SEASAGI_HEADLESS_CONTROL_PORT=" + controlPort,
			// Points explicitly at the isolated directory so no credential lands in the user's real keychain (headless mode does not use the keychain anyway).
			"SEASAGI_KEYCHAIN_DIR=" + filepath.Join(root, "keychain"),
		},
	}
}

// StartClient builds and launches the client headless gateway, returning the process handle once ready.
func StartClient(t *testing.T, env *ClientEnv) *Proc {
	t.Helper()
	bin := buildClientBinary(t)
	return startProcWithProbe(t, env.Root, "seasagi-client", bin, env.Env, env.GatewayURL, func() error {
		return waitGatewayReady(env.GatewayURL, env.Token, 30*time.Second)
	})
}

// buildClientBinary builds the Wails app binary in the client module directory (reusing the in-process cache).
// Headless mode never enters the Wails runtime, but the binary is still the real product artifact (including cgo / Security.framework).
func buildClientBinary(t *testing.T) string {
	t.Helper()
	src := filepath.Join(workspaceRoot(t), "SeasAGI-Client", "src-app")
	return cachedBinary(t, "client-seasagi", src, ".")
}

// waitGatewayReady polls the token-protected /v1/models and treats a 200 as the gateway being ready.
func waitGatewayReady(baseURL, token string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	var lastErr error = fmt.Errorf("尚未探测")
	for time.Now().Before(deadline) {
		req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/models", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("/v1/models 返回 %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("等待客户端网关就绪超时，最后一次探测: %w", lastErr)
}
