package routing

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// 回归：cost 选择策略原先只看渠道类型且比较方向反了，会把更贵的渠道排在前面。
// 现在必须按真实模型单价升序（最便宜优先）。
func TestSortCandidatesByPolicyCostPrefersCheaperModel(t *testing.T) {
	r := &Resolver{}
	candidates := []expandedCandidate{
		{channel: config.Channel{ChannelID: "plat", ChannelType: "platform"}, model: "gpt-4o"},
		{channel: config.Channel{ChannelID: "cust", ChannelType: "custom"}, model: "gpt-4o-mini"},
	}
	got := r.sortCandidatesByPolicy(candidates, "cost")
	if len(got) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(got))
	}
	if got[0].model != "gpt-4o-mini" {
		t.Fatalf("cost policy should rank cheaper gpt-4o-mini first, got %q", got[0].model)
	}
}

// 回归：latency 选择策略原先比较方向反了，会把低延迟渠道排到后面。
func TestSortCandidatesByPolicyLatencyPrefersFaster(t *testing.T) {
	r := &Resolver{}
	RecordLatency("policy-fast-chan", 120)
	RecordLatency("policy-slow-chan", 2500)
	candidates := []expandedCandidate{
		{channel: config.Channel{ChannelID: "policy-slow-chan", ChannelType: "platform"}, model: "gpt-4o"},
		{channel: config.Channel{ChannelID: "policy-fast-chan", ChannelType: "custom"}, model: "gpt-4o"},
	}
	got := r.sortCandidatesByPolicy(candidates, "latency")
	if got[0].channel.ChannelID != "policy-fast-chan" {
		t.Fatalf("latency policy should rank faster channel first, got %q", got[0].channel.ChannelID)
	}
}
