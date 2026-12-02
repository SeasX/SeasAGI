package channelsync

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/policy"
)

// newTestStore 在隔离 HOME 下创建通道存储，避免污染真实 ~/.seasagi。
func newTestStore(t *testing.T) *channel.Store {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s := channel.NewStore()
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// 空快照不产生任何改动。
func TestMergeOnceEmptySnapshot(t *testing.T) {
	s := newTestStore(t)
	if got := MergeOnce(s, nil); got != 0 {
		t.Fatalf("空快照新增 %d 个通道，期望 0", got)
	}
	if got := len(s.ListChannels()); got != 0 {
		t.Fatalf("空快照后通道数 = %d，期望 0", got)
	}
}

// 控制面新通道被补入本地 store，且不带凭证、初始不健康。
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

	// 幂等：再次合并不应重复新增。
	if got := MergeOnce(s, snaps); got != 0 {
		t.Fatalf("重复合并新增 %d 个通道，期望 0", got)
	}
}

// 本地已有通道（含凭证与运维状态）不得被控制面快照覆盖。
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

// 缺少 channel_id 或 base_url 的快照项被安全跳过。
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
