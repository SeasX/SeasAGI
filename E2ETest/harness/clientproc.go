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

// ClientEnv 是客户端无头网关的一次运行环境：
// 隔离 HOME 下的配置文件、随机本地访问令牌、独立网关端口。
type ClientEnv struct {
	Root       string
	GatewayURL string
	ControlURL string
	Token      string
	Env        []string
}

// NewClientEnv 生成客户端运行环境并写好隔离配置：
// 单一 openai 兼容通道指向假上游，模型 gpt-4o-mini，关闭 RTK/Caveman，保证转发语义可断言。
func NewClientEnv(t *testing.T, upstreamURL string) *ClientEnv {
	t.Helper()
	return NewClientEnvWithConfig(t, nil, []map[string]any{
		ClientChannel("e2e_client_upstream", upstreamURL, "gpt-4o-mini"),
	})
}

// ClientChannel 构造一条 openai 兼容的客户端本地通道（供组合与多通道用例复用）。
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

// NewClientEnvWithConfig 生成客户端运行环境：
// extra 会覆盖默认 config 字段（如 rate_limit / security / model_combos），channels 为本地通道列表。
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
			// 显式指向隔离目录，避免任何凭证落到用户真实钥匙串（headless 模式本身不使用钥匙串）。
			"SEASAGI_KEYCHAIN_DIR=" + filepath.Join(root, "keychain"),
		},
	}
}

// StartClient 编译并拉起客户端无头网关，就绪后返回进程句柄。
func StartClient(t *testing.T, env *ClientEnv) *Proc {
	t.Helper()
	bin := buildClientBinary(t)
	return startProcWithProbe(t, env.Root, "seasagi-client", bin, env.Env, env.GatewayURL, func() error {
		return waitGatewayReady(env.GatewayURL, env.Token, 30*time.Second)
	})
}

// buildClientBinary 在客户端 module 目录编译 Wails 应用二进制（进程内缓存复用）。
// 无头模式不进入 Wails 运行时，但二进制仍是真实产品产物（含 cgo / Security.framework）。
func buildClientBinary(t *testing.T) string {
	t.Helper()
	src := filepath.Join(workspaceRoot(t), "SeasAGI-Client", "src-app")
	return cachedBinary(t, "client-seasagi", src, ".")
}

// waitGatewayReady 轮询受令牌保护的 /v1/models，返回 200 视为网关就绪。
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
