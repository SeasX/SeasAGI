package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// TranslateToChatCompletions converts a Responses API request into a Chat Completions request
func TranslateToChatCompletions(req *ResponsesRequest) (map[string]any, error) {
	chatReq := map[string]any{
		"model": req.Model,
	}

	// instructions → system message
	var messages []map[string]any
	if req.Instructions != "" {
		messages = append(messages, map[string]any{
			"role":    "system",
			"content": req.Instructions,
		})
	}

	// input → messages
	inputMessages, err := translateInputToMessages(req.Input)
	if err != nil {
		return nil, fmt.Errorf("translate input: %w", err)
	}
	messages = append(messages, inputMessages...)
	chatReq["messages"] = messages

	// Parameter mapping
	if req.Temperature != nil {
		chatReq["temperature"] = *req.Temperature
	}
	if req.MaxOutputTokens != nil {
		chatReq["max_tokens"] = *req.MaxOutputTokens
	}
	if req.TopP != nil {
		chatReq["top_p"] = *req.TopP
	}
	if req.Stream {
		chatReq["stream"] = true
	}
	if len(req.Tools) > 0 {
		chatReq["tools"] = req.Tools
	}

	return chatReq, nil
}

// translateInputToMessages converts the input field into messages
func translateInputToMessages(input json.RawMessage) ([]map[string]any, error) {
	if len(input) == 0 {
		return nil, nil
	}

	// Try parsing as a string
	var inputStr string
	if err := json.Unmarshal(input, &inputStr); err == nil {
		return []map[string]any{
			{"role": "user", "content": inputStr},
		}, nil
	}

	// Try parsing as an array
	var inputItems []map[string]any
	if err := json.Unmarshal(input, &inputItems); err != nil {
		return nil, fmt.Errorf("input must be string or array, got: %s", string(input))
	}

	var messages []map[string]any
	for _, item := range inputItems {
		role, _ := item["role"].(string)
		if role == "" {
			role = "user"
		}
		content := item["content"]
		messages = append(messages, map[string]any{
			"role":    role,
			"content": content,
		})
	}

	if len(messages) == 0 {
		return nil, fmt.Errorf("no messages found in input")
	}
	return messages, nil
}

// TranslateFromChatCompletions converts a Chat Completions response into a Responses API response
func TranslateFromChatCompletions(chatResp map[string]any, model string) (*ResponsesResponse, error) {
	// The Response object id must start with resp_; the chatcmpl-* returned by the upstream Chat Completions cannot be reused directly,
	// otherwise local continuation binding (P1-5) cannot recognize the response id.
	id, _ := chatResp["id"].(string)
	if !strings.HasPrefix(id, "resp_") {
		id = fmt.Sprintf("resp_%d", time.Now().UnixNano())
	}

	// Extract the text and tool calls from choices[0].message
	choices, _ := chatResp["choices"].([]any)
	var outputText string
	var toolCalls []any
	if len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			if msg, ok := choice["message"].(map[string]any); ok {
				if content, ok := msg["content"].(string); ok {
					outputText = content
				}
				toolCalls = toAnySlice(msg["tool_calls"])
			}
		}
	}

	// Extract usage
	usage, _ := chatResp["usage"].(map[string]any)
	inputTokens, _ := usage["prompt_tokens"].(float64)
	outputTokens, _ := usage["completion_tokens"].(float64)
	totalTokens, _ := usage["total_tokens"].(float64)

	// Responses' message.content must be an array structure (an array of output_text items).
	output := make([]ResponseOutputItem, 0, 1+len(toolCalls))
	if outputText != "" || len(toolCalls) == 0 {
		output = append(output, ResponseOutputItem{
			Type:   "message",
			ID:     "msg_0",
			Role:   "assistant",
			Status: "completed",
			Content: []map[string]any{
				{
					"type":        "output_text",
					"text":        outputText,
					"annotations": []any{},
				},
			},
		})
	}
	for i, raw := range toolCalls {
		tc, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := tc["function"].(map[string]any)
		name, _ := fn["name"].(string)
		args, _ := fn["arguments"].(string)
		callID, _ := tc["id"].(string)
		if callID == "" {
			callID = fmt.Sprintf("call_%d", i)
		}
		output = append(output, ResponseOutputItem{
			Type:      "function_call",
			ID:        fmt.Sprintf("fc_%d", i),
			Status:    "completed",
			CallID:    callID,
			Name:      name,
			Arguments: args,
		})
	}

	return &ResponsesResponse{
		ID:     id,
		Object: "response",
		Status: "completed",
		Model:  model,
		Output: output,
		Usage: ResponsesUsage{
			InputTokens:  int(inputTokens),
			OutputTokens: int(outputTokens),
			TotalTokens:  int(totalTokens),
		},
		CreatedAt: time.Now().Unix(),
	}, nil
}

// toAnySlice supports both []any and []map[string]any tool call container shapes.
func toAnySlice(value any) []any {
	switch list := value.(type) {
	case []any:
		return list
	case []map[string]any:
		result := make([]any, 0, len(list))
		for _, item := range list {
			result = append(result, item)
		}
		return result
	default:
		return nil
	}
}

// TranslateFromChatCompletionsBytes converts a Chat Completions JSON response into Responses JSON
func TranslateFromChatCompletionsBytes(chatRespJSON []byte, model string) ([]byte, error) {
	var chatResp map[string]any
	if err := json.Unmarshal(chatRespJSON, &chatResp); err != nil {
		return nil, err
	}
	resp, err := TranslateFromChatCompletions(chatResp, model)
	if err != nil {
		return nil, err
	}
	return json.Marshal(resp)
}
