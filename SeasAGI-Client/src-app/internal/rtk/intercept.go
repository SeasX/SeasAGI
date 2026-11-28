package rtk

// ApplyPipelineToMessages compresses tool results in request messages,
// truncating/deduplicating large command outputs before forwarding to the upstream model to reduce token consumption.
// Unrecognized output formats are kept as-is (applyFilter leaves TypeUnknown untouched).
//
// 覆盖三种协议形态：
//   - OpenAI Chat：role=tool / role=function，content 为字符串；
//   - Anthropic Messages：tool_result 内容块挂在 user 消息上（content 为字符串或 text 块数组）；
//   - Gemini：parts 中的 functionResponse.response 字符串结果字段。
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
		if role == "tool" || role == "function" {
			if content, ok := msg["content"].(string); ok {
				msg["content"] = pipeline.ProcessToolResult(content)
			}
			continue
		}
		switch content := msg["content"].(type) {
		case []any:
			for _, raw := range content {
				if block, ok := raw.(map[string]any); ok {
					compressProtocolBlock(block, pipeline)
				}
			}
		case []map[string]any:
			for _, block := range content {
				compressProtocolBlock(block, pipeline)
			}
		}
	}
	return messages
}

// compressProtocolBlock 压缩协议原生内容块中的工具输出。
func compressProtocolBlock(block map[string]any, pipeline *Pipeline) {
	switch blockType, _ := block["type"].(string); blockType {
	case "tool_result":
		switch content := block["content"].(type) {
		case string:
			block["content"] = pipeline.ProcessToolResult(content)
		case []any:
			compressTextBlocks(content, pipeline)
		case []map[string]any:
			for _, inner := range content {
				compressTextBlock(inner, pipeline)
			}
		}
	default:
		// Gemini 原生 parts：{"functionResponse": {"response": {"output": "..."}}}
		if fr, ok := block["functionResponse"].(map[string]any); ok {
			compressGeminiFunctionResponse(fr, pipeline)
		}
	}
}

// compressTextBlocks 压缩 text 块数组中的文本。
func compressTextBlocks(blocks []any, pipeline *Pipeline) {
	for _, raw := range blocks {
		if inner, ok := raw.(map[string]any); ok {
			compressTextBlock(inner, pipeline)
		}
	}
}

// compressTextBlock 压缩单个 text 块。
func compressTextBlock(block map[string]any, pipeline *Pipeline) {
	if blockType, _ := block["type"].(string); blockType != "text" {
		return
	}
	if text, ok := block["text"].(string); ok {
		block["text"] = pipeline.ProcessToolResult(text)
	}
}

// compressGeminiFunctionResponse 压缩 Gemini 结构化工具返回中的字符串结果字段。
// 结构化字段（对象/数组）保持不变，避免破坏上游期望的 JSON 结构。
func compressGeminiFunctionResponse(fr map[string]any, pipeline *Pipeline) {
	response, ok := fr["response"].(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"output", "result", "content"} {
		if text, ok := response[key].(string); ok {
			response[key] = pipeline.ProcessToolResult(text)
		}
	}
}
