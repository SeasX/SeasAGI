package gateway

import "testing"

func TestInjectScenarioSystemPromptPrependsNewSystemMessage(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "你好"},
	}
	got := injectScenarioSystemPrompt(messages, "  你是通用助手  ")
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0]["role"] != "system" || got[0]["content"] != "你是通用助手" {
		t.Errorf("first message = %#v, want system prompt", got[0])
	}
	if got[1]["role"] != "user" {
		t.Errorf("second message role = %v, want user", got[1]["role"])
	}
}

func TestInjectScenarioSystemPromptMergesExistingSystemMessage(t *testing.T) {
	messages := []map[string]any{
		{"role": "system", "content": "用户自定义约束"},
		{"role": "user", "content": "hi"},
	}
	got := injectScenarioSystemPrompt(messages, "场景提示词")
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0]["content"] != "场景提示词\n\n用户自定义约束" {
		t.Errorf("merged content = %q", got[0]["content"])
	}
}

func TestInjectScenarioSystemPromptHandlesBlockContent(t *testing.T) {
	messages := []map[string]any{
		{"role": "system", "content": []any{map[string]any{"type": "text", "text": "约束"}}},
	}
	got := injectScenarioSystemPrompt(messages, "场景提示词")
	blocks, ok := got[0]["content"].([]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("content = %#v, want 2 blocks", got[0]["content"])
	}
	first, _ := blocks[0].(map[string]any)
	if first["text"] != "场景提示词" {
		t.Errorf("first block = %#v", first)
	}
}

func TestInjectScenarioSystemPromptEmptyPromptIsNoop(t *testing.T) {
	messages := []map[string]any{{"role": "user", "content": "hi"}}
	got := injectScenarioSystemPrompt(messages, "   ")
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
}
