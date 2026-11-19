package routing

import (
	"context"
	"fmt"
	"sync"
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

// FusionExecutor is the executor interface (decoupled; does not depend on a concrete provider package)
type FusionExecutor interface {
	Execute(ctx context.Context, model string, channelID string, messages []map[string]any) (string, error)
}

// ExecuteFusion fans out to multiple models concurrently and synthesizes the collected responses with the judge model
func ExecuteFusion(ctx context.Context, cfg FusionConfig, messages []map[string]any, executor FusionExecutor) (string, error) {
	if len(cfg.PanelTargets) == 0 {
		return "", fmt.Errorf("no panel targets")
	}
	if executor == nil {
		return "", fmt.Errorf("no executor")
	}

	maxParallel := cfg.MaxParallel
	if maxParallel <= 0 {
		maxParallel = len(cfg.PanelTargets)
	}

	// Concurrent fan-out
	type result struct {
		model    string
		response string
		err      error
	}

	results := make([]result, len(cfg.PanelTargets))
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup

	for i, target := range cfg.PanelTargets {
		wg.Add(1)
		go func(idx int, t FusionTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			resp, err := executor.Execute(ctx, t.Model, t.ChannelID, messages)
			results[idx] = result{model: t.Model, response: resp, err: err}
		}(i, target)
	}
	wg.Wait()

	// Collect the successful responses
	var responses []string
	for _, r := range results {
		if r.err != nil {
			continue
		}
		responses = append(responses, fmt.Sprintf("[Model: %s]\n%s", r.model, r.response))
	}

	if len(responses) == 0 {
		return "", fmt.Errorf("all panel targets failed")
	}

	// If only one succeeded and there is no judge model, return it directly
	if len(responses) == 1 && cfg.JudgeModel == "" {
		return results[0].response, nil
	}

	// Judge synthesis
	if cfg.JudgeModel == "" {
		// Concatenate and return when there is no judge
		combined := ""
		for _, r := range responses {
			combined += r + "\n\n"
		}
		return combined, nil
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
		return joinResponses(responses), nil
	}
	return synthesized, nil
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
