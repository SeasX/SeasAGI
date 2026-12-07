package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ParseGeminiPath parses the model and action from a native Gemini path:
// /v1beta/models/{model}:generateContent → ("{model}", "generateContent").
func ParseGeminiPath(path string) (model, action string) {
	const marker = "/models/"
	idx := strings.Index(path, marker)
	if idx < 0 {
		return "", ""
	}
	rest := path[idx+len(marker):]
	if rest == "" {
		return "", ""
	}
	if i := strings.Index(rest, ":"); i >= 0 {
		return rest[:i], rest[i+1:]
	}
	return strings.Trim(rest, "/"), ""
}

type GeminiTranslator struct{}

func (GeminiTranslator) Match(body map[string]any) bool {
	_, hasContents := body["contents"]
	return hasContents
}

func (GeminiTranslator) SourceFormat() Format { return FormatGemini }

func (GeminiTranslator) ToCanonical(body map[string]any) (*CanonicalRequest, error) {
	model, _ := body["model"].(string)
	if model == "" {
		model, _ = body["modelName"].(string)
	}
	if model == "" {
		return nil, fmt.Errorf("model is required for Gemini request")
	}

	contents, ok := body["contents"].([]interface{})
	if !ok || len(contents) == 0 {
		return nil, fmt.Errorf("contents is required for Gemini request")
	}

	messages := make([]map[string]any, 0, len(contents))
	callIDByName := make(map[string]string)
	for _, item := range contents {
		part, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := part["role"].(string)
		openAIRole := geminiRoleToOpenAI(role)

		parts, _ := part["parts"].([]interface{})
		if len(parts) == 0 {
			continue
		}

		contentParts := make([]map[string]any, 0, len(parts))
		toolCalls := make([]map[string]any, 0)
		toolResults := make([]map[string]any, 0)

		for _, p := range parts {
			partMap, ok := p.(map[string]any)
			if !ok {
				continue
			}
			switch {
			case partMap["text"] != nil:
				if text, ok := partMap["text"].(string); ok && text != "" {
					contentParts = append(contentParts, map[string]any{
						"type": "text",
						"text": text,
					})
				}
			case partMap["inlineData"] != nil:
				if inlineData, ok := partMap["inlineData"].(map[string]any); ok {
					mimeType, _ := inlineData["mimeType"].(string)
					data, _ := inlineData["data"].(string)
					contentParts = append(contentParts, map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": fmt.Sprintf("data:%s;base64,%s", mimeType, data),
						},
					})
				}
			case partMap["functionCall"] != nil:
				// Gemini functionCall -> OpenAI assistant.tool_calls, otherwise the tool call request would be dropped inside the gateway.
				fc, ok := partMap["functionCall"].(map[string]any)
				if !ok {
					continue
				}
				name, _ := fc["name"].(string)
				if name == "" {
					continue
				}
				id := fmt.Sprintf("call_%s_%d", name, len(toolCalls))
				callIDByName[name] = id
				argsJSON := "{}"
				if args, err := json.Marshal(fc["args"]); err == nil && string(args) != "null" && len(args) > 0 {
					argsJSON = string(args)
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   id,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": argsJSON,
					},
				})
			case partMap["functionResponse"] != nil:
				// Gemini functionResponse -> OpenAI role=tool message.
				fr, ok := partMap["functionResponse"].(map[string]any)
				if !ok {
					continue
				}
				name, _ := fr["name"].(string)
				id := callIDByName[name]
				if id == "" {
					id = fmt.Sprintf("call_%s", name)
				}
				payload := "{}"
				if b, err := json.Marshal(fr["response"]); err == nil {
					payload = string(b)
				}
				toolResults = append(toolResults, map[string]any{
					"role":         "tool",
					"tool_call_id": id,
					"name":         name,
					"content":      payload,
				})
			}
		}

		messages = append(messages, toolResults...)

		if len(contentParts) == 0 && len(toolCalls) == 0 {
			continue
		}

		// Keep plain text as a string form, avoiding unnecessarily changing the upstream contract.
		if len(toolCalls) == 0 && len(contentParts) == 1 {
			if t, _ := contentParts[0]["type"].(string); t == "text" {
				messages = append(messages, map[string]any{
					"role":    openAIRole,
					"content": contentParts[0]["text"],
				})
				continue
			}
		}

		message := map[string]any{"role": openAIRole, "content": ""}
		if len(contentParts) > 0 {
			message["content"] = contentParts
		}
		if len(toolCalls) > 0 {
			message["tool_calls"] = toolCalls
		}
		messages = append(messages, message)
	}

	systemInstruction := ""
	if si, ok := body["systemInstruction"].(map[string]any); ok {
		if parts, ok := si["parts"].([]interface{}); ok && len(parts) > 0 {
			if p, ok := parts[0].(map[string]any); ok {
				systemInstruction, _ = p["text"].(string)
			}
		}
	}

	if systemInstruction != "" {
		sysMsg := map[string]any{
			"role":    "system",
			"content": systemInstruction,
		}
		messages = append([]map[string]any{sysMsg}, messages...)
	}

	stream := false
	if genConfig, ok := body["generationConfig"].(map[string]any); ok {
		if s, ok := genConfig["stream"].(bool); ok {
			stream = s
		}
	}

	return &CanonicalRequest{
		Model:        model,
		Messages:     messages,
		Stream:       stream,
		Extra:        collectExtra(body, "model", "modelName", "contents", "systemInstruction", "generationConfig"),
		SourceFormat: FormatGemini,
	}, nil
}

func geminiRoleToOpenAI(role string) string {
	switch role {
	case "user":
		return "user"
	case "model":
		return "assistant"
	case "system":
		return "system"
	default:
		return "user"
	}
}

func CanonicalToGemini(req *CanonicalRequest) map[string]any {
	contents := make([]map[string]any, 0)
	var systemParts []map[string]any
	// tool_call_id -> tool name: OpenAI role=tool carries only the id, while Gemini functionResponse needs name.
	toolNames := make(map[string]string)

	for _, msg := range req.Messages {
		role, _ := msg["role"].(string)

		if role == "system" {
			switch content := msg["content"].(type) {
			case string:
				if content != "" {
					systemParts = append(systemParts, map[string]any{"text": content})
				}
			case []any:
				for _, raw := range content {
					if part, ok := raw.(map[string]any); ok {
						if text, ok := part["text"].(string); ok && text != "" {
							systemParts = append(systemParts, map[string]any{"text": text})
						}
					}
				}
			}
			continue
		}

		if role == "tool" || role == "function" {
			name := ""
			if id, _ := msg["tool_call_id"].(string); id != "" {
				name = toolNames[id]
			}
			if direct, _ := msg["name"].(string); name == "" && direct != "" {
				name = direct
			}
			if name == "" {
				name = "tool"
			}
			part := map[string]any{
				"functionResponse": map[string]any{
					"name":     name,
					"response": geminiFunctionResponsePayload(msg["content"]),
				},
			}
			// Consecutive tool results are merged into the same user content (Gemini requires functionResponse under the user role).
			if n := len(contents); n > 0 && contents[n-1]["role"] == "user" && onlyFunctionResponses(contents[n-1]) {
				existing, _ := contents[n-1]["parts"].([]map[string]any)
				contents[n-1]["parts"] = append(existing, part)
			} else {
				contents = append(contents, map[string]any{
					"role":  "user",
					"parts": []map[string]any{part},
				})
			}
			continue
		}

		parts := openAIContentToGeminiParts(msg["content"])
		if role == "assistant" {
			for _, raw := range toAnySlice(msg["tool_calls"]) {
				tc, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				fn, _ := tc["function"].(map[string]any)
				name, _ := fn["name"].(string)
				if name == "" {
					continue
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{
						"name": name,
						"args": parseToolArguments(fn["arguments"]),
					},
				})
				if id, _ := tc["id"].(string); id != "" {
					toolNames[id] = name
				}
			}
		}

		if len(parts) > 0 {
			contents = append(contents, map[string]any{
				"role":  openAIRoleToGemini(role),
				"parts": parts,
			})
		}
	}

	result := map[string]any{
		"model":    req.Model,
		"contents": contents,
	}

	if len(systemParts) > 0 {
		result["systemInstruction"] = map[string]any{
			"parts": systemParts,
		}
	}

	if req.Stream {
		result["generationConfig"] = map[string]any{
			"stream": true,
		}
	}

	for k, v := range req.Extra {
		result[k] = v
	}

	return result
}

// geminiFunctionResponsePayload wraps the tool return content into the object structure Gemini expects.
func geminiFunctionResponsePayload(content any) map[string]any {
	switch c := content.(type) {
	case string:
		return map[string]any{"output": c}
	case map[string]any:
		return c
	case []any:
		return map[string]any{"output": c}
	default:
		return map[string]any{}
	}
}

// parseToolArguments parses OpenAI function.arguments (a JSON string) into an object.
// On invalid JSON it wraps it as {"raw": ...}, avoiding feeding an unparseable string directly to the upstream.
func parseToolArguments(v any) map[string]any {
	switch a := v.(type) {
	case map[string]any:
		return a
	case string:
		trimmed := strings.TrimSpace(a)
		if trimmed == "" {
			return map[string]any{}
		}
		var m map[string]any
		if json.Unmarshal([]byte(trimmed), &m) == nil && m != nil {
			return m
		}
		return map[string]any{"raw": trimmed}
	default:
		return map[string]any{}
	}
}

// onlyFunctionResponses reports whether a content contains only functionResponse parts.
func onlyFunctionResponses(content map[string]any) bool {
	parts, _ := content["parts"].([]map[string]any)
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if _, ok := p["functionResponse"]; !ok {
			return false
		}
	}
	return true
}

func openAIRoleToGemini(role string) string {
	switch role {
	case "user", "system":
		return "user"
	case "assistant":
		return "model"
	default:
		return "user"
	}
}

func openAIContentToGeminiParts(content any) []map[string]any {
	switch c := content.(type) {
	case string:
		if c == "" {
			return nil
		}
		return []map[string]any{{"text": c}}
	case []interface{}:
		parts := make([]map[string]any, 0, len(c))
		for _, item := range c {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			partType, _ := part["type"].(string)
			switch partType {
			case "text", "":
				if text, ok := part["text"].(string); ok && text != "" {
					parts = append(parts, map[string]any{"text": text})
				}
			case "image_url":
				if imgURL, ok := part["image_url"].(map[string]any); ok {
					url, _ := imgURL["url"].(string)
					if len(url) > 22 && url[:22] == "data:image/" {
						idx := 0
						for i := 5; i < len(url); i++ {
							if url[i] == ';' {
								idx = i
								break
							}
						}
						mimeType := url[5:idx]
						semicolonIdx := idx + 8
						if semicolonIdx < len(url) {
							data := url[semicolonIdx:]
							parts = append(parts, map[string]any{
								"inlineData": map[string]any{
									"mimeType": mimeType,
									"data":     data,
								},
							})
						}
					}
				}
			}
		}
		return parts
	default:
		return nil
	}
}
