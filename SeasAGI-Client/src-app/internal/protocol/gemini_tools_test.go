package protocol

import (
	"encoding/json"
	"testing"
)

// TestGeminiToCanonicalKeepsToolCalls verifies that Gemini-native functionCall/functionResponse are no longer dropped by the parsing layer.
func TestGeminiToCanonicalKeepsToolCalls(t *testing.T) {
	body := map[string]any{
		"model": "gemini-2.0-flash",
		"contents": []any{
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"text": "check the weather"}},
			},
			map[string]any{
				"role": "model",
				"parts": []any{
					map[string]any{"functionCall": map[string]any{
						"name": "get_weather",
						"args": map[string]any{"city": "Shanghai"},
					}},
				},
			},
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{"functionResponse": map[string]any{
						"name":     "get_weather",
						"response": map[string]any{"output": "sunny"},
					}},
				},
			},
		},
	}

	req, err := (GeminiTranslator{}).ToCanonical(body)
	if err != nil {
		t.Fatalf("ToCanonical: %v", err)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("expected 3 canonical messages, got %d: %+v", len(req.Messages), req.Messages)
	}

	assistant := req.Messages[1]
	if assistant["role"] != "assistant" {
		t.Fatalf("expected assistant message, got %v", assistant["role"])
	}
	toolCalls, ok := assistant["tool_calls"].([]map[string]any)
	if !ok || len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool_call, got %+v", assistant["tool_calls"])
	}
	fn, _ := toolCalls[0]["function"].(map[string]any)
	if fn["name"] != "get_weather" {
		t.Errorf("unexpected tool name: %v", fn["name"])
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(fn["arguments"].(string)), &args); err != nil {
		t.Fatalf("tool arguments should be valid JSON: %v", err)
	}
	if args["city"] != "Shanghai" {
		t.Errorf("unexpected tool arguments: %v", args)
	}

	toolMsg := req.Messages[2]
	if toolMsg["role"] != "tool" {
		t.Fatalf("expected tool message, got %v", toolMsg["role"])
	}
	if toolMsg["tool_call_id"] != toolCalls[0]["id"] {
		t.Errorf("tool_call_id should reference the generated call id, got %v", toolMsg["tool_call_id"])
	}
	if toolMsg["content"] == "" {
		t.Error("tool message content must not be empty")
	}
}

// TestCanonicalToGeminiEmitsFunctionParts verifies that OpenAI tool_calls / role=tool can be converted back to Gemini parts.
func TestCanonicalToGeminiEmitsFunctionParts(t *testing.T) {
	req := &CanonicalRequest{
		Model: "gemini-2.0-flash",
		Messages: []map[string]any{
			{"role": "user", "content": "check the weather"},
			{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{
					"id":   "call_1",
					"type": "function",
					"function": map[string]any{
						"name":      "get_weather",
						"arguments": `{"city":"Shanghai"}`,
					},
				},
			}},
			{"role": "tool", "tool_call_id": "call_1", "content": "sunny"},
		},
	}

	out := CanonicalToGemini(req)
	contents, _ := out["contents"].([]map[string]any)
	if len(contents) != 3 {
		t.Fatalf("expected 3 contents, got %d: %+v", len(contents), contents)
	}

	assistantParts, _ := contents[1]["parts"].([]map[string]any)
	if len(assistantParts) != 1 {
		t.Fatalf("expected 1 assistant part, got %+v", assistantParts)
	}
	fc, ok := assistantParts[0]["functionCall"].(map[string]any)
	if !ok {
		t.Fatalf("expected functionCall part, got %+v", assistantParts[0])
	}
	if fc["name"] != "get_weather" {
		t.Errorf("unexpected function name: %v", fc["name"])
	}
	args, _ := fc["args"].(map[string]any)
	if args["city"] != "Shanghai" {
		t.Errorf("unexpected function args: %v", args)
	}

	toolContents := contents[2]
	if toolContents["role"] != "user" {
		t.Errorf("functionResponse must be in a user content, got %v", toolContents["role"])
	}
	toolParts, _ := toolContents["parts"].([]map[string]any)
	fr, ok := toolParts[0]["functionResponse"].(map[string]any)
	if !ok {
		t.Fatalf("expected functionResponse part, got %+v", toolParts[0])
	}
	if fr["name"] != "get_weather" {
		t.Errorf("functionResponse should reuse the tool name from tool_calls, got %v", fr["name"])
	}
	response, _ := fr["response"].(map[string]any)
	if response["output"] != "sunny" {
		t.Errorf("unexpected functionResponse payload: %v", response)
	}
}
