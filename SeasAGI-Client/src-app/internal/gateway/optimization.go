package gateway

import "strings"

// injectScenarioSystemPrompt 把"组合优化"场景的系统提示词合并进消息列表：
//   - 已有 system 消息：提示词前插到其内容之前，保留用户原有的 system 约束在后；
//   - 没有 system 消息：新增一条 system 消息放在最前面。
//
// 该函数只修改 canonical messages，调用方负责在写回 rawBody 之前执行。
func injectScenarioSystemPrompt(messages []map[string]any, prompt string) []map[string]any {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return messages
	}
	for i, msg := range messages {
		role, _ := msg["role"].(string)
		if !strings.EqualFold(role, "system") {
			continue
		}
		switch content := msg["content"].(type) {
		case string:
			if strings.TrimSpace(content) == "" {
				msg["content"] = prompt
			} else {
				msg["content"] = prompt + "\n\n" + content
			}
		case []any:
			msg["content"] = append([]any{map[string]any{"type": "text", "text": prompt}}, content...)
		default:
			msg["content"] = prompt
		}
		messages[i] = msg
		return messages
	}
	result := make([]map[string]any, 0, len(messages)+1)
	result = append(result, map[string]any{"role": "system", "content": prompt})
	return append(result, messages...)
}
