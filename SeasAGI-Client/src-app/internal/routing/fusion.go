package routing

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// FusionConfig is the Fusion routing configuration
type FusionConfig struct {
	PanelTargets    []FusionTarget `json:"panel_targets"`    // Fan-out target list
	JudgeModel      string         `json:"judge_model"`      // Judge model
	JudgeChannel    string         `json:"judge_channel"`    // Judge channel
	MaxParallel     int            `json:"max_parallel"`     // Maximum parallelism
	SynthesisPrompt string         `json:"synthesis_prompt"` // Synthesis prompt
}

// FusionTarget is a fan-out target
type FusionTarget struct {
	Model     string `json:"model"`
	ChannelID string `json:"channel_id"`
}

// FusionPanelResult 是单个面板模型的执行结果（供网关写入链路观测数据）。
type FusionPanelResult struct {
	Model     string
	ChannelID string
	Response  string
	Err       error
	LatencyMs int64
}

// FusionExecutor is the executor interface (decoupled; does not depend on a concrete provider package)
type FusionExecutor interface {
	Execute(ctx context.Context, model string, channelID string, messages []map[string]any) (string, error)
}

// ExecuteFusion fans out to multiple models concurrently and synthesizes the collected responses with the judge model
func ExecuteFusion(ctx context.Context, cfg FusionConfig, messages []map[string]any, executor FusionExecutor) (string, error) {
	text, _, err := ExecuteFusionDetailed(ctx, cfg, messages, executor)
	return text, err
}

// ExecuteFusionDetailed 与 ExecuteFusion 行为一致，额外返回每个面板模型的执行结果。
func ExecuteFusionDetailed(ctx context.Context, cfg FusionConfig, messages []map[string]any, executor FusionExecutor) (string, []FusionPanelResult, error) {
	if len(cfg.PanelTargets) == 0 {
		return "", nil, fmt.Errorf("no panel targets")
	}
	if executor == nil {
		return "", nil, fmt.Errorf("no executor")
	}

	maxParallel := cfg.MaxParallel
	if maxParallel <= 0 || maxParallel > len(cfg.PanelTargets) {
		maxParallel = len(cfg.PanelTargets)
	}

	results := make([]FusionPanelResult, len(cfg.PanelTargets))
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup

	for i, target := range cfg.PanelTargets {
		wg.Add(1)
		go func(idx int, t FusionTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			start := time.Now()
			resp, err := executor.Execute(ctx, t.Model, t.ChannelID, messages)
			results[idx] = FusionPanelResult{
				Model:     t.Model,
				ChannelID: t.ChannelID,
				Response:  resp,
				Err:       err,
				LatencyMs: time.Since(start).Milliseconds(),
			}
		}(i, target)
	}
	wg.Wait()

	// Collect the successful responses (the first success is also the fallback for the single-success case)
	var responses []string
	firstSuccess := -1
	for i, r := range results {
		if r.Err != nil {
			continue
		}
		if firstSuccess < 0 {
			firstSuccess = i
		}
		responses = append(responses, fmt.Sprintf("[Model: %s]\n%s", r.Model, r.Response))
	}

	if len(responses) == 0 {
		return "", results, fmt.Errorf("all panel targets failed")
	}

	// If only one succeeded and there is no judge model, return it directly.
	// 注意必须返回「成功的那一个」，而不是 results[0]（第一个目标可能已经失败）。
	if len(responses) == 1 && cfg.JudgeModel == "" {
		return results[firstSuccess].Response, results, nil
	}

	// Judge synthesis
	if cfg.JudgeModel == "" {
		// Concatenate and return when there is no judge
		return joinResponses(responses), results, nil
	}

	synthesisPrompt := cfg.SynthesisPrompt
	if synthesisPrompt == "" {
		synthesisPrompt = "You are a synthesis judge. Given the following responses from multiple AI models, synthesize a single comprehensive answer that combines the best elements of all responses:\n\n"
	}

	judgeMessages := []map[string]any{
		{"role": "system", "content": synthesisPrompt},
		{"role": "user", "content": joinResponses(responses)},
	}

	synthesized, err := executor.Execute(ctx, cfg.JudgeModel, cfg.JudgeChannel, judgeMessages)
	if err != nil {
		// Return the concatenation when the judge fails
		return joinResponses(responses), results, nil
	}
	return synthesized, results, nil
}

// joinResponses concatenates multiple responses
func joinResponses(responses []string) string {
	result := ""
	for i, r := range responses {
		if i > 0 {
			result += "\n---\n"
		}
		result += r
	}
	return result
}
