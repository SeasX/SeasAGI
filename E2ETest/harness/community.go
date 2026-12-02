package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// SeedCommunityRelayChannel 在隔离 HOME 下写入 relay 的本地通道文件。
//
// 社区版 relay 的真实契约是：上游通道来自 ~/.seasagi/relay-channels.json（或同名 SQLite），
// 平台侧的 /internal/channels/snapshot 虽被 policy 缓存拉取，但数据面并未消费它。
// 因此社区版 E2E 必须按这一真实契约注入通道，而不是伪造平台下发。
func SeedCommunityRelayChannel(t *testing.T, env *Env, upstreamURL string) {
	t.Helper()
	dir := filepath.Join(env.Root, ".seasagi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("SeedCommunityRelayChannel: 创建 %s: %v", dir, err)
	}
	payload := map[string]any{
		"channels": []map[string]any{{
			"channel_id":    "e2e_community",
			"provider_type": "openai",
			"display_name":  "E2E Community Upstream",
			"base_url":      upstreamURL,
			"api_key":       "e2e-upstream-key",
			"enabled":       true,
			"models":        []string{"gpt-4o-mini"},
			"weight":        100,
		}},
		"mappings": []any{},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("SeedCommunityRelayChannel: 序列化通道: %v", err)
	}
	path := filepath.Join(dir, "relay-channels.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("SeedCommunityRelayChannel: 写入 %s: %v", path, err)
	}
}
