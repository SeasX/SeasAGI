package routing

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

// mockFusionExecutor is a mock executor
type mockFusionExecutor struct {
	mu        sync.Mutex
	calls     int32
	failModel string
	responses map[string]string
}

func (m *mockFusionExecutor) Execute(ctx context.Context, model string, channelID string, messages []map[string]any) (string, error) {
	atomic.AddInt32(&m.calls, 1)
	if model == m.failModel {
		return "", errors.New("simulated failure")
	}
	if resp, ok := m.responses[model]; ok {
		return resp, nil
	}
	return "response from " + model, nil
}

func TestFusionParallel(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "model-a", ChannelID: "ch1"},
			{Model: "model-b", ChannelID: "ch2"},
			{Model: "model-c", ChannelID: "ch3"},
		},
	}
	exec := &mockFusionExecutor{}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if result == "" {
		t.Error("expected non-empty result")
	}
	if atomic.LoadInt32(&exec.calls) != 3 {
		t.Errorf("expected 3 calls, got %d", exec.calls)
	}
}

func TestFusionJudgeSynthesis(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "model-a", ChannelID: "ch1"},
			{Model: "model-b", ChannelID: "ch2"},
		},
		JudgeModel:   "judge-model",
		JudgeChannel: "judge-ch",
	}
	exec := &mockFusionExecutor{
		responses: map[string]string{
			"judge-model": "synthesized answer",
		},
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if result != "synthesized answer" {
		t.Errorf("expected synthesized answer, got %s", result)
	}
}

func TestFusionPartialFailure(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "model-a", ChannelID: "ch1"},
			{Model: "fail-model", ChannelID: "ch2"},
			{Model: "model-c", ChannelID: "ch3"},
		},
		JudgeModel: "judge-model",
	}
	exec := &mockFusionExecutor{
		failModel: "fail-model",
		responses: map[string]string{
			"judge-model": "synthesized from partial",
		},
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if result != "synthesized from partial" {
		t.Errorf("expected synthesized from partial, got %s", result)
	}
}

func TestFusionMaxParallel(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "m1", ChannelID: "ch1"},
			{Model: "m2", ChannelID: "ch2"},
			{Model: "m3", ChannelID: "ch3"},
			{Model: "m4", ChannelID: "ch4"},
		},
		MaxParallel: 2,
	}
	exec := &mockFusionExecutor{}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	_, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if atomic.LoadInt32(&exec.calls) != 4 {
		t.Errorf("expected 4 calls, got %d", exec.calls)
	}
}

func TestFusionAllFail(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "fail-1", ChannelID: "ch1"},
			{Model: "fail-2", ChannelID: "ch2"},
		},
	}
	exec2 := &allFailExecutor{}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	_, err := ExecuteFusion(context.Background(), cfg, messages, exec2)
	if err == nil {
		t.Error("expected error when all targets fail")
	}
}

type allFailExecutor struct{}

func (e *allFailExecutor) Execute(ctx context.Context, model string, channelID string, messages []map[string]any) (string, error) {
	return "", errors.New("all fail")
}

func TestFusionNoTargets(t *testing.T) {
	cfg := FusionConfig{}
	exec := &mockFusionExecutor{}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	_, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err == nil {
		t.Error("expected error for no targets")
	}
}

func TestFusionSingleSuccessNoJudge(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "only-model", ChannelID: "ch1"},
		},
	}
	exec := &mockFusionExecutor{
		responses: map[string]string{"only-model": "single response"},
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if result != "single response" {
		t.Errorf("expected 'single response', got %s", result)
	}
}

func TestFusionJudgeFailureFallback(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "model-a", ChannelID: "ch1"},
		},
		JudgeModel: "fail-judge",
	}
	exec := &mockFusionExecutor{
		failModel: "fail-judge",
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	// Should return the concatenation when the judge fails
	if result == "" {
		t.Error("expected non-empty fallback result")
	}
}

// TestFusionSingleSuccessSkipsFailedFirstTarget covers a regression: when the first panel fails and only a later one succeeds,
// it must return the successful target's answer rather than results[0] (an empty string).
func TestFusionSingleSuccessSkipsFailedFirstTarget(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "fail-model", ChannelID: "ch1"},
			{Model: "ok-model", ChannelID: "ch2"},
		},
	}
	exec := &mockFusionExecutor{
		failModel: "fail-model",
		responses: map[string]string{"ok-model": "the only good answer"},
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	result, err := ExecuteFusion(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusion: %v", err)
	}
	if result != "the only good answer" {
		t.Errorf("expected the successful panel response, got %q", result)
	}
}

// TestFusionDetailedResultsCarryLatencyAndErrors verifies that detailed results include each panel's latency and error, for the trace log.
func TestFusionDetailedResultsCarryLatencyAndErrors(t *testing.T) {
	cfg := FusionConfig{
		PanelTargets: []FusionTarget{
			{Model: "fail-model", ChannelID: "ch1"},
			{Model: "ok-model", ChannelID: "ch2"},
		},
	}
	exec := &mockFusionExecutor{
		failModel: "fail-model",
		responses: map[string]string{"ok-model": "answer"},
	}
	messages := []map[string]any{{"role": "user", "content": "test"}}

	_, results, err := ExecuteFusionDetailed(context.Background(), cfg, messages, exec)
	if err != nil {
		t.Fatalf("ExecuteFusionDetailed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 panel results, got %d", len(results))
	}
	if results[0].Err == nil {
		t.Error("expected first panel to carry an error")
	}
	if results[1].Err != nil || results[1].Response != "answer" {
		t.Errorf("expected second panel success with answer, got %+v", results[1])
	}
	if results[1].LatencyMs < 0 {
		t.Error("latency must not be negative")
	}
}
