package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// maxFusionPanelSize caps the Fusion panel size: a Combo may have many steps, and fanning all of them out multiplies cost and latency.
const maxFusionPanelSize = 8

// fusionStepKey is the lookup key for the panel executor, preventing different models on the same channel from being mixed up.
func fusionStepKey(channelID, model string) string {
	return channelID + "\x00" + model
}

// fusionStepExecutor lands Fusion panel/judge calls on a concrete channel (calls the upstream executor directly, without looping back through the gateway).
type fusionStepExecutor struct {
	svc   *Service
	steps map[string]routing.PlanStep
}

func (e *fusionStepExecutor) Execute(ctx context.Context, model, channelID string, messages []map[string]any) (string, error) {
	step, ok := e.steps[fusionStepKey(channelID, model)]
	if !ok {
		return "", fmt.Errorf("fusion: channel %s / model %s is not resolved", channelID, model)
	}
	cfg, err := e.svc.providerConfigForChannel(step.Channel)
	if err != nil {
		return "", err
	}
	resp, err := providers.ResolveExecutor(cfg).ChatCompletions(ctx, cfg, &providers.UpstreamRequest{
		Model:    model,
		Messages: messages,
		Stream:   false,
	})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	text, ok := extractAssistantText(data)
	if !ok {
		return "", fmt.Errorf("fusion: empty response from %s", model)
	}
	return text, nil
}

// extractAssistantText extracts the first assistant text from an OpenAI-compatible response.
func extractAssistantText(data []byte) (string, bool) {
	var payload struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || len(payload.Choices) == 0 {
		return "", false
	}
	content := payload.Choices[0].Message.Content
	return content, content != ""
}

// executeFusion calls the panel models concurrently per the Combo's fusion config, optionally synthesizing with a judge model.
// It returns the synthesized text and a per-panel trace (for step-by-step routing display in the request log).
func (s *Service) executeFusion(ctx context.Context, plan []routing.PlanStep, combo config.ModelCombo, messages []map[string]any) (string, []logs.RouteStep, error) {
	steps := make(map[string]routing.PlanStep, len(plan))
	targets := make([]routing.FusionTarget, 0, len(plan))
	seen := make(map[string]bool, len(plan))

	for _, step := range plan {
		if len(targets) >= maxFusionPanelSize {
			break
		}
		// Token market Grant must go through the enterprise relay's /relay/* protocol, which is beyond the panel executor's capability.
		if config.IsMarketGrantChannelID(step.Channel.ChannelID) {
			continue
		}
		key := fusionStepKey(step.Channel.ChannelID, step.UpstreamModel)
		if seen[key] {
			continue
		}
		seen[key] = true
		steps[key] = step
		targets = append(targets, routing.FusionTarget{
			Model:     step.UpstreamModel,
			ChannelID: step.Channel.ChannelID,
		})
	}
	if len(targets) == 0 {
		return "", nil, fmt.Errorf("fusion: no eligible panel channels (only BYOK channels are supported)")
	}

	judgeModel := strings.TrimSpace(combo.FusionJudgeModel)
	judgeChannel := ""
	if judgeModel != "" {
		_, judgeSteps, err := s.resolver.ResolveChatPlan(judgeModel, "chat", nil)
		if err == nil && len(judgeSteps) > 0 && !config.IsMarketGrantChannelID(judgeSteps[0].Channel.ChannelID) {
			judge := judgeSteps[0]
			judgeChannel = judge.Channel.ChannelID
			key := fusionStepKey(judge.Channel.ChannelID, judgeModel)
			steps[key] = routing.PlanStep{Channel: judge.Channel, UpstreamModel: judgeModel, StepRole: "fusion_judge"}
		} else {
			// When the judge model is unavailable, fall back to concatenating all panel answers to avoid failing the whole request.
			judgeModel = ""
		}
	}

	executor := &fusionStepExecutor{svc: s, steps: steps}
	text, panelResults, err := routing.ExecuteFusionDetailed(ctx, routing.FusionConfig{
		PanelTargets:    targets,
		JudgeModel:      judgeModel,
		JudgeChannel:    judgeChannel,
		MaxParallel:     combo.FusionMaxParallel,
		SynthesisPrompt: combo.FusionSynthesisPrompt,
	}, messages, executor)

	routeSteps := make([]logs.RouteStep, 0, len(panelResults)+1)
	for _, r := range panelResults {
		step := logs.RouteStep{
			ChannelID:     r.ChannelID,
			UpstreamModel: r.Model,
			StepRole:      "fusion_panel",
			Status:        "success",
			LatencyMs:     r.LatencyMs,
		}
		if r.Err != nil {
			step.Status = "failure"
			step.Error = s.sanitizeClientError(r.Err.Error())
		}
		routeSteps = append(routeSteps, step)
	}
	if judgeModel != "" && err == nil {
		routeSteps = append(routeSteps, logs.RouteStep{
			ChannelID:     judgeChannel,
			UpstreamModel: judgeModel,
			StepRole:      "fusion_judge",
			Status:        "success",
		})
	}

	return text, routeSteps, err
}

// estimateMessagesTokens roughly estimates the token count of a message list (Fusion responses have no upstream usage, so it can only be estimated locally).
func estimateMessagesTokens(messages []map[string]any) int64 {
	data, err := json.Marshal(messages)
	if err != nil {
		return 0
	}
	return int64(protocol.EstimateTokens(string(data)))
}
