package rtk

// ApplyPipelineToMessages compresses tool results in request messages,
// truncating/deduplicating large command outputs before forwarding to the upstream model to reduce token consumption.
// Unrecognized output formats are kept as-is (applyFilter leaves TypeUnknown untouched).
//
// Covers three protocol shapes:
//   - OpenAI Chat: role=tool / role=function, with content as a string;
//   - Anthropic Messages: the tool_result content block hangs off a user message (content is a string or a text block array);
//   - Gemini: the functionResponse.response string result field in parts.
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

// compressProtocolBlock compresses tool output in a protocol-native content block.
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
		// Gemini-native parts: {"functionResponse": {"response": {"output": "..."}}}
		if fr, ok := block["functionResponse"].(map[string]any); ok {
			compressGeminiFunctionResponse(fr, pipeline)
		}
	}
}

// compressTextBlocks compresses text in a text block array.
func compressTextBlocks(blocks []any, pipeline *Pipeline) {
	for _, raw := range blocks {
		if inner, ok := raw.(map[string]any); ok {
			compressTextBlock(inner, pipeline)
		}
	}
}

// compressTextBlock compresses a single text block.
func compressTextBlock(block map[string]any, pipeline *Pipeline) {
	if blockType, _ := block["type"].(string); blockType != "text" {
		return
	}
	if text, ok := block["text"].(string); ok {
		block["text"] = pipeline.ProcessToolResult(text)
	}
}

// compressGeminiFunctionResponse compresses the string result field in Gemini's structured tool return.
// Structured fields (objects/arrays) are kept unchanged, avoiding breaking the JSON structure expected by the upstream.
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
