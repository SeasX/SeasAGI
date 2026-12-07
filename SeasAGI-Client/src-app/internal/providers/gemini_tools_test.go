package providers

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// TestTranslateGeminiResponseToolCalls verifies that Gemini functionCall is converted to OpenAI tool_calls instead of being dropped.
func TestTranslateGeminiResponseToolCalls(t *testing.T) {
	upstream := `{"candidates":[{"content":{"parts":[` +
		`{"text":"let me check"},` +
		`{"functionCall":{"name":"get_weather","args":{"city":"Shanghai"}}}` +
		`]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15}}`

	body, headers, err := translateGeminiResponse(io.NopCloser(strings.NewReader(upstream)), "gemini-2.0-flash")
	if err != nil {
		t.Fatalf("translateGeminiResponse: %v", err)
	}
	defer body.Close()
	if headers.Get("Content-Type") != "application/json" {
		t.Errorf("unexpected content type: %s", headers.Get("Content-Type"))
	}

	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var payload struct {
		Choices []struct {
			Message struct {
				Content   string           `json:"content"`
				ToolCalls []map[string]any `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Choices) != 1 {
		t.Fatalf("expected 1 choice, got %d", len(payload.Choices))
	}
	choice := payload.Choices[0]
	if choice.Message.Content != "let me check" {
		t.Errorf("unexpected content: %q", choice.Message.Content)
	}
	if len(choice.Message.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %+v", choice.Message.ToolCalls)
	}
	fn, _ := choice.Message.ToolCalls[0]["function"].(map[string]any)
	if fn["name"] != "get_weather" {
		t.Errorf("unexpected tool name: %v", fn["name"])
	}
	if choice.FinishReason != "tool_calls" {
		t.Errorf("finish_reason should be tool_calls, got %q", choice.FinishReason)
	}
}
