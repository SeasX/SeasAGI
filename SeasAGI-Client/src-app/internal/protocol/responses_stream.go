package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
)

// TranslateStream converts a Chat Completions SSE stream into a Responses API SSE event stream
// Input: Chat Completions SSE format (data: {...}\n\n)
// Output: Responses API SSE format (event: {...}\n\n)
func TranslateStream(chatSSELine string) (string, bool) {
	chatSSELine = strings.TrimSpace(chatSSELine)
	if chatSSELine == "" {
		return "", false
	}
	if chatSSELine == "data: [DONE]" {
		return "event: response.completed\ndata: {\"type\":\"response.completed\"}\n\n", true
	}
	if !strings.HasPrefix(chatSSELine, "data: ") {
		return "", false
	}

	dataStr := strings.TrimPrefix(chatSSELine, "data: ")
	var chunk map[string]any
	if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
		return "", false
	}

	// Extract delta
	choices, _ := chunk["choices"].([]any)
	if len(choices) == 0 {
		return "", false
	}
	choice, _ := choices[0].(map[string]any)
	delta, _ := choice["delta"].(map[string]any)
	content, _ := delta["content"].(string)

	if content == "" {
		return "", false
	}

	// Convert to a Responses API event
	event := map[string]any{
		"type":  "response.output_text.delta",
		"delta": content,
	}
	eventJSON, _ := json.Marshal(event)
	return fmt.Sprintf("event: response.output_text.delta\ndata: %s\n\n", string(eventJSON)), true
}

// CreateResponseCreatedEvent creates a response.created event
func CreateResponseCreatedEvent(model string) string {
	event := map[string]any{
		"type":  "response.created",
		"model": model,
	}
	eventJSON, _ := json.Marshal(event)
	return fmt.Sprintf("event: response.created\ndata: %s\n\n", string(eventJSON))
}

// ChatStreamUsage extracts usage from a Chat Completions streaming chunk (supports both prompt/completion and input/output naming).
// It returns (input tokens, output tokens, whether usage is present).
func ChatStreamUsage(chunk map[string]any) (int, int, bool) {
	raw, ok := chunk["usage"].(map[string]any)
	if !ok || len(raw) == 0 {
		return 0, 0, false
	}
	in := int(toFloat(raw["prompt_tokens"]))
	if in == 0 {
		in = int(toFloat(raw["input_tokens"]))
	}
	out := int(toFloat(raw["completion_tokens"]))
	if out == 0 {
		out = int(toFloat(raw["output_tokens"]))
	}
	return in, out, true
}

// CreateResponseCompletedEvent creates a response.completed event
func CreateResponseCompletedEvent(model string, inputTokens, outputTokens int) string {
	return CreateResponseCompletedEventEx(model, inputTokens, outputTokens, false)
}

// CreateResponseCompletedEventEx creates a response.completed event; estimated indicates that usage is locally estimated.
func CreateResponseCompletedEventEx(model string, inputTokens, outputTokens int, estimated bool) string {
	usage := map[string]any{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"total_tokens":  inputTokens + outputTokens,
	}
	if estimated {
		usage["cost_estimated"] = true
	}
	event := map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"status": "completed",
			"model":  model,
			"usage":  usage,
		},
	}
	eventJSON, _ := json.Marshal(event)
	return fmt.Sprintf("event: response.completed\ndata: %s\n\n", string(eventJSON))
}
