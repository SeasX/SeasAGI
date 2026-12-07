package routing

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// Regression: the cost selection strategy previously only looked at channel type and had the comparison reversed, ranking more expensive channels first.
// It must now sort by real model unit price ascending (cheapest first).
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

// Regression: the latency selection strategy previously had the comparison reversed, ranking low-latency channels behind.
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
