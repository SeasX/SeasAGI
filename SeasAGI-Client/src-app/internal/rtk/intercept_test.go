package rtk

import (
	"reflect"
	"strings"
	"testing"
)

func bigToolOutput() string {
	lines := []string{"diff --git a/big.go b/big.go"}
	for i := 0; i < 60; i++ {
		lines = append(lines, "+"+strings.Repeat("data", 40))
	}
	return strings.Join(lines, "\n")
}

func TestApplyPipelineToMessagesNilPipeline(t *testing.T) {
	msgs := []map[string]any{{"role": "tool", "content": bigToolOutput()}}
	if got := ApplyPipelineToMessages(msgs, nil); !reflect.DeepEqual(got, msgs) {
		t.Error("nil pipeline must return messages unchanged")
	}
}

func TestApplyPipelineToMessagesDisabled(t *testing.T) {
	p := NewPipeline(false, 8000)
	original := bigToolOutput()
	msgs := []map[string]any{{"role": "tool", "content": original}}
	ApplyPipelineToMessages(msgs, p)
	if msgs[0]["content"] != original {
		t.Error("disabled pipeline must not modify tool content")
	}
}

func TestApplyPipelineToMessagesOnlyToolRolesCompressed(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()
	assistant := "thinking " + strings.Repeat("x", 300)
	system := strings.Repeat("y", 300)
	msgs := []map[string]any{
		{"role": "user", "content": "run it"},
		{"role": "tool", "content": original},
		{"role": "function", "content": original},
		{"role": "assistant", "content": assistant},
		{"role": "system", "content": system},
	}
	ApplyPipelineToMessages(msgs, p)

	if got := msgs[1]["content"].(string); len(got) >= len(original) {
		t.Errorf("tool content should be compressed: got %d chars, want < %d", len(got), len(original))
	}
	if got := msgs[2]["content"].(string); len(got) >= len(original) {
		t.Errorf("function content should be compressed: got %d chars, want < %d", len(got), len(original))
	}
	if msgs[0]["content"] != "run it" {
		t.Error("user content must be preserved")
	}
	if msgs[3]["content"] != assistant {
		t.Error("assistant content must be preserved (model output direction)")
	}
	if msgs[4]["content"] != system {
		t.Error("system content must be preserved")
	}
}

func TestApplyPipelineToMessagesNonStringContent(t *testing.T) {
	p := NewPipeline(true, 1000)
	arr := []any{map[string]any{"type": "text", "text": "output"}}
	msgs := []map[string]any{{"role": "tool", "content": arr}}
	ApplyPipelineToMessages(msgs, p)
	if !reflect.DeepEqual(msgs[0]["content"], arr) {
		t.Error("non-string tool content must be preserved")
	}
}

// TestApplyPipelineToMessagesAnthropicToolResult verifies that Anthropic-native tool_result content blocks are also compressed.
func TestApplyPipelineToMessagesAnthropicToolResult(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()
	msgs := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": original},
			map[string]any{"type": "text", "text": "keep me"},
		}},
	}
	ApplyPipelineToMessages(msgs, p)

	blocks := msgs[0]["content"].([]any)
	toolResult := blocks[0].(map[string]any)
	if got := toolResult["content"].(string); len(got) >= len(original) {
		t.Errorf("anthropic tool_result content should be compressed: got %d chars, want < %d", len(got), len(original))
	}
	if text := blocks[1].(map[string]any)["text"]; text != "keep me" {
		t.Error("non tool_result blocks must be preserved")
	}
}

// TestApplyPipelineToMessagesAnthropicNestedTextBlocks verifies that the text block array inside tool_result is also compressed.
func TestApplyPipelineToMessagesAnthropicNestedTextBlocks(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()
	msgs := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "content": []any{
				map[string]any{"type": "text", "text": original},
			}},
		}},
	}
	ApplyPipelineToMessages(msgs, p)

	block := msgs[0]["content"].([]any)[0].(map[string]any)
	inner := block["content"].([]any)[0].(map[string]any)
	if got := inner["text"].(string); len(got) >= len(original) {
		t.Errorf("nested anthropic text block should be compressed: got %d chars, want < %d", len(got), len(original))
	}
}

// TestApplyPipelineToMessagesGeminiFunctionResponse verifies that Gemini functionResponse string output is compressed.
func TestApplyPipelineToMessagesGeminiFunctionResponse(t *testing.T) {
	p := NewPipeline(true, 1000)
	original := bigToolOutput()
	msgs := []map[string]any{
		{"role": "user", "content": []any{
			map[string]any{"functionResponse": map[string]any{
				"name":     "run_command",
				"response": map[string]any{"output": original},
			}},
		}},
	}
	ApplyPipelineToMessages(msgs, p)

	fr := msgs[0]["content"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	output := fr["response"].(map[string]any)["output"].(string)
	if len(output) >= len(original) {
		t.Errorf("gemini functionResponse output should be compressed: got %d chars, want < %d", len(output), len(original))
	}
}
