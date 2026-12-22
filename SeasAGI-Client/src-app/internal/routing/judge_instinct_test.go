package routing

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
)

func TestRulesJudgeCodeRequest(t *testing.T) {
	msgs := []map[string]interface{}{
		{"role": "user", "content": "write a function in go to parse this config file"},
	}
	got := DefaultJudge().Judge(msgs)
	if got.Scenario != "code_logic" {
		t.Fatalf("Scenario = %q, want code_logic", got.Scenario)
	}
	if got.Source != "rules" {
		t.Fatalf("Source = %q, want rules", got.Source)
	}
	if got.Sticky {
		t.Fatal("single-turn request should not be sticky")
	}
}

func TestRulesJudgeStickyAndToolCalls(t *testing.T) {
	msgs := []map[string]interface{}{
		{"role": "user", "content": "hello"},
		{"role": "assistant", "content": "hi", "tool_calls": []interface{}{map[string]interface{}{"id": "1"}}},
		{"role": "user", "content": "continue"},
	}
	got := RulesJudge{}.Judge(msgs)
	if !got.Sticky {
		t.Fatal("multi-turn session should be sticky")
	}
	if !got.ToolCalls {
		t.Fatal("assistant tool_calls should mark ToolCalls")
	}
}

type stubJudge struct {
	name string
	conf float64
}

func (s stubJudge) Name() string { return s.name }
func (s stubJudge) Judge(messages []map[string]interface{}) Judgment {
	return Judgment{TaskType: "chat", Scenario: "casual", Complexity: "balanced", Confidence: s.conf, Source: s.name}
}

func TestJudgeChainEscalatesPastUnsureJudge(t *testing.T) {
	chain := JudgeChain{Judges: []Judge{stubJudge{"weak", 0.3}, stubJudge{"strong", 0.9}}, Threshold: 0.6}
	got := chain.Judge(nil)
	if got.Source != "strong" {
		t.Fatalf("Source = %q, want strong (first judge below threshold)", got.Source)
	}
	// No judge above threshold: the most confident one still answers.
	chain2 := JudgeChain{Judges: []Judge{stubJudge{"a", 0.2}, stubJudge{"b", 0.4}}, Threshold: 0.9}
	if got := chain2.Judge(nil); got.Source != "b" {
		t.Fatalf("Source = %q, want b (most confident fallback)", got.Source)
	}
}

func TestBuildInstinctAndSuggest(t *testing.T) {
	var entries []logs.RequestLog
	// Channel A: 20 code_logic requests, 19 success, 1×429, fast.
	for i := 0; i < 20; i++ {
		e := logs.RequestLog{ChannelID: "A", IntentScenario: "code_logic", Status: "success", HTTPStatus: 200, DurationMs: 300}
		if i == 0 {
			e.Status, e.HTTPStatus = "error", 429
		}
		entries = append(entries, e)
	}
	// Channel B: 3/3 success — perfect rate, tiny sample.
	for i := 0; i < 3; i++ {
		entries = append(entries, logs.RequestLog{ChannelID: "B", IntentScenario: "code_logic", Status: "success", HTTPStatus: 200, DurationMs: 100})
	}
	// Noise: no scenario / no channel — must be skipped.
	entries = append(entries, logs.RequestLog{ChannelID: "A", Status: "success", HTTPStatus: 200})
	entries = append(entries, logs.RequestLog{IntentScenario: "code_logic", Status: "success", HTTPStatus: 200})

	stats := BuildInstinct(entries)
	if len(stats) != 2 {
		t.Fatalf("stats = %d cells, want 2", len(stats))
	}
	sug := SuggestForScenario(stats, "code_logic", 5)
	if len(sug) != 1 || sug[0].ChannelID != "A" {
		t.Fatalf("suggestions = %+v, want only A (B below min samples)", sug)
	}
	if sug[0].RateLimitRate != 0.05 {
		t.Fatalf("RateLimitRate = %v, want 0.05", sug[0].RateLimitRate)
	}
	// With min samples lowered, A still outranks B on Wilson confidence
	// despite B's perfect raw rate and lower latency.
	sug2 := SuggestForScenario(stats, "code_logic", 1)
	if len(sug2) != 2 || sug2[0].ChannelID != "A" {
		t.Fatalf("suggestions = %+v, want A first on confidence", sug2)
	}
	if sug2[0].Confidence <= sug2[1].Confidence {
		t.Fatalf("confidence ordering broken: A %.3f vs B %.3f", sug2[0].Confidence, sug2[1].Confidence)
	}
}
