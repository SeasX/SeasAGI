package gateway

import "strings"

// injectScenarioSystemPrompt merges the "combo optimization" scenario's system prompt into the message list:
//   - if a system message already exists: prepend the prompt to its content, keeping the user's own system constraints after it;
//   - if there is no system message: add a new system message at the very front.
//
// This function only modifies canonical messages; the caller is responsible for writing them back to rawBody.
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
