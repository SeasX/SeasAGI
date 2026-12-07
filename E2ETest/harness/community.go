package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// SeedCommunityRelayChannel writes the relay's local channel file under an isolated HOME.
//
// The real contract of the community relay is: upstream channels come from ~/.seasagi/relay-channels.json (or the same-named SQLite file),
// while the platform's /internal/channels/snapshot is pulled by the policy cache but never consumed by the data plane.
// Community E2E must therefore inject channels following this real contract rather than faking a platform push.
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
