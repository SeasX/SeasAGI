package rtk

// ApplyPipelineToMessages compresses tool results in request messages (role=tool/function),
// truncating/deduplicating large command outputs before forwarding to the upstream model to reduce token consumption.
// Unrecognized output formats are kept as-is (applyFilter leaves TypeUnknown untouched).
//
// Note: only the request direction (tool output → model) is compressed. The response direction
// (model → client) must pass through unchanged: the model-generated tool_calls arguments are tool
// inputs and message.content is the final answer; truncating/deduplicating them would directly corrupt
// tool inputs and user-visible answers without any upstream token savings.
func ApplyPipelineToMessages(messages []map[string]any, pipeline *Pipeline) []map[string]any {
	if pipeline == nil || !pipeline.Enabled {
		return messages
	}
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role != "tool" && role != "function" {
			continue
		}
		content, ok := msg["content"].(string)
		if !ok {
			continue
		}
		msg["content"] = pipeline.ProcessToolResult(content)
	}
	return messages
}
