package channelsync

import (
	"os"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/policy"
)

// newTestStore creates a channel store under an isolated HOME so the real ~/.seasagi is not touched.
func newTestStore(t *testing.T) *channel.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	s, err := channel.NewStore()
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// An empty snapshot changes nothing.
func TestMergeOnceEmptySnapshot(t *testing.T) {
	s := newTestStore(t)
	if got := MergeOnce(s, nil); got != 0 {
		t.Fatalf("空快照新增 %d 个通道，期望 0", got)
	}
	if got := len(s.ListChannels()); got != 0 {
		t.Fatalf("空快照后通道数 = %d，期望 0", got)
	}
}

// New channels from the control plane are added to the local store without credentials and initially unhealthy.
func TestMergeOnceAddsControlPlaneChannel(t *testing.T) {
	s := newTestStore(t)
	snaps := []policy.ChannelSnapshot{{
		ChannelID:    "cp_channel",
		ProviderType: "openai",
		BaseURL:      "https://cp.example.com",
		Enabled:      true,
		Models:       []string{"gpt-4o-mini"},
	}}

	if got := MergeOnce(s, snaps); got != 1 {
		t.Fatalf("新增 %d 个通道，期望 1", got)
	}
	ch, ok := s.GetChannel("cp_channel")
	if !ok {
		t.Fatal("控制面通道未被合并进本地 store")
	}
	if ch.APIKey != "" {
		t.Fatalf("合并通道不应携带凭证，实际 api_key = %q", ch.APIKey)
	}
	if ch.Health.Healthy {
		t.Fatal("合并通道初始应为不健康（等待本地补齐凭证）")
	}
	if len(ch.Models) != 1 || ch.Models[0] != "gpt-4o-mini" {
		t.Fatalf("合并通道模型 = %v，期望 [gpt-4o-mini]", ch.Models)
	}

	// Idempotent: merging again must not add duplicates.
	if got := MergeOnce(s, snaps); got != 0 {
		t.Fatalf("重复合并新增 %d 个通道，期望 0", got)
	}
}

// Channels that already exist locally (with credentials and operational state) must not be overwritten by the control-plane snapshot.
func TestMergeOnceDoesNotOverwriteLocalChannel(t *testing.T) {
	s := newTestStore(t)
	s.AddChannel(channel.Channel{
		ChannelID: "local_channel",
		BaseURL:   "https://local.example.com",
		APIKey:    "sk-local",
		Enabled:   true,
		Models:    []string{"gpt-4o-mini"},
		Weight:    42,
		Health:    channel.HealthStatus{Healthy: true},
	})

	MergeOnce(s, []policy.ChannelSnapshot{{
		ChannelID: "local_channel",
		BaseURL:   "https://cp.example.com",
		Enabled:   true,
		Models:    []string{"other-model"},
	}})

	ch, ok := s.GetChannel("local_channel")
	if !ok {
		t.Fatal("本地通道丢失")
	}
	if ch.APIKey != "sk-local" {
		t.Fatalf("本地凭证被覆盖：api_key = %q", ch.APIKey)
	}
	if ch.BaseURL != "https://local.example.com" {
		t.Fatalf("本地 base_url 被覆盖：%q", ch.BaseURL)
	}
	if ch.Weight != 42 {
		t.Fatalf("本地权重被覆盖：%d", ch.Weight)
	}
	if !ch.Health.Healthy {
		t.Fatal("本地健康状态被覆盖为不健康")
	}
}

// Snapshot entries missing channel_id or base_url are skipped safely.
func TestMergeOnceSkipsIncompleteSnapshot(t *testing.T) {
	s := newTestStore(t)
	snaps := []policy.ChannelSnapshot{
		{ChannelID: "", BaseURL: "https://a.example.com"},
		{ChannelID: "no_base", BaseURL: ""},
	}
	if got := MergeOnce(s, snaps); got != 0 {
		t.Fatalf("不完整快照新增 %d 个通道，期望 0", got)
	}
}
