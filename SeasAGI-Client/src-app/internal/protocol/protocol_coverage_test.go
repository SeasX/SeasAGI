package protocol

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// --- convert.go ---

func TestCovConvertOpenAIResponseToSource(t *testing.T) {
	chatJSON := []byte(`{"id":"chatcmpl-1","model":"gpt-4o","choices":[{"message":{"content":"Hi","tool_calls":[{"id":"call_1","function":{"name":"f","arguments":"{\"a\":1}"}},{"id":"call_2","function":{"name":"g","arguments":"not json"}},{"id":"call_3","function":{"name":"h"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":5}}`)

	// OpenAI Chat: passthrough unchanged.
	got, err := ConvertOpenAIResponseToSource(chatJSON, FormatOpenAIChat, "gpt-4o")
	if err != nil || !bytes.Equal(got, chatJSON) {
		t.Fatalf("expected passthrough, err=%v", err)
	}

	// Empty body: passthrough.
	got, err = ConvertOpenAIResponseToSource(nil, FormatAnthropic, "m")
	if err != nil || len(got) != 0 {
		t.Fatalf("expected empty passthrough, err=%v got=%q", err, got)
	}

	// Anthropic conversion.
	out, err := ConvertOpenAIResponseToSource(chatJSON, FormatAnthropic, "gpt-4o")
	if err != nil {
		t.Fatalf("anthropic convert: %v", err)
	}
	var anthropic map[string]any
	if err := json.Unmarshal(out, &anthropic); err != nil {
		t.Fatalf("unmarshal anthropic out: %v", err)
	}
	content, _ := anthropic["content"].([]any)
	if len(content) != 4 {
		t.Fatalf("expected 4 content blocks (1 text + 3 tool_use), got %d: %v", len(content), content)
	}
	if anthropic["stop_reason"] != "tool_use" {
		t.Errorf("expected tool_use stop reason, got %v", anthropic["stop_reason"])
	}

	// Responses conversion.
	out, err = ConvertOpenAIResponseToSource(chatJSON, FormatOpenAIResponses, "gpt-4o")
	if err != nil {
		t.Fatalf("responses convert: %v", err)
	}
	var responses map[string]any
	if err := json.Unmarshal(out, &responses); err != nil {
		t.Fatalf("unmarshal responses out: %v", err)
	}
	if responses["object"] != "response" {
		t.Errorf("expected response object, got %v", responses["object"])
	}

	// Default format: passthrough unchanged.
	got, err = ConvertOpenAIResponseToSource(chatJSON, FormatGemini, "gpt-4o")
	if err != nil || !bytes.Equal(got, chatJSON) {
		t.Fatalf("expected gemini passthrough, err=%v", err)
	}

	// Invalid JSON with non-chat source: returns error and original body.
	bad := []byte(`{invalid`)
	got, err = ConvertOpenAIResponseToSource(bad, FormatAnthropic, "m")
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
	if !bytes.Equal(got, bad) {
		t.Errorf("expected original body on error")
	}
}

func TestCovConvertOpenAIToAnthropicEdge(t *testing.T) {
	// Missing id generates one; nil tool call skipped; empty args; empty finish_reason.
	chat := map[string]any{
		"choices": []any{
			map[string]any{
				"message": map[string]any{
					"content": "",
					"tool_calls": []any{
						nil,
						map[string]any{"id": "x", "function": map[string]any{"name": "n", "arguments": ""}},
					},
				},
				"finish_reason": "",
			},
		},
	}
	out := convertOpenAIToAnthropic(chat, "m1")
	if id, _ := out["id"].(string); id == "" {
		t.Error("expected generated id")
	}
	content, _ := out["content"].([]map[string]any)
	if len(content) != 1 {
		t.Fatalf("expected 1 tool_use block, got %d", len(content))
	}
	if content[0]["type"] != "tool_use" {
		t.Errorf("expected tool_use, got %v", content[0]["type"])
	}

	// choices not an array → defaults.
	out = convertOpenAIToAnthropic(map[string]any{"choices": "nope"}, "")
	content2, _ := out["content"].([]map[string]any)
	if len(content2) != 0 {
		t.Errorf("expected empty content, got %v", content2)
	}
	if out["stop_reason"] != "end_turn" {
		t.Errorf("expected end_turn, got %v", out["stop_reason"])
	}
}

func TestCovAnthropicStopReason(t *testing.T) {
	cases := []struct {
		finish string
		tool   bool
		want   string
	}{
		{"stop", true, "tool_use"},
		{"tool_calls", false, "tool_use"},
		{"length", false, "max_tokens"},
		{"stop", false, "end_turn"},
		{"other", false, "end_turn"},
	}
	for _, tc := range cases {
		if got := anthropicStopReason(tc.finish, tc.tool); got != tc.want {
			t.Errorf("anthropicStopReason(%q,%v)=%q want %q", tc.finish, tc.tool, got, tc.want)
		}
	}
}

func TestCovWriteAnthropicStream(t *testing.T) {
	input := strings.Join([]string{
		"event: ignored",
		"data:",
		`data: {"id":"chatcmpl-1","model":"gpt-4o","usage":{"prompt_tokens":5,"completion_tokens":7},"choices":[{"delta":{"role":"assistant"}}]}`,
		`data: {"choices":[{"delta":{"content":"Hello"}}]}`,
		`data: {"choices":[{"delta":{"content":" world"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"foo","arguments":"{\"a\""}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":":1}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"name":"bar","arguments":"{}"}}]}}]}`,
		`data: {"choices":[null]}`,
		`data: {"choices":[{"finish_reason":"tool_calls"}]}`,
		`data: not-json`,
		`data: [DONE]`,
	}, "\n")

	var buf bytes.Buffer
	writeAnthropicStream(&buf, strings.NewReader(input), "gpt-4o")
	out := buf.String()

	for _, want := range []string{
		"event: message_start",
		`"id":"chatcmpl-1"`,
		"event: content_block_start",
		"event: content_block_delta",
		`"text_delta"`,
		`"input_json_delta"`,
		"event: content_block_stop",
		"event: message_delta",
		`"stop_reason":"tool_use"`,
		"event: message_stop",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}
	// Usage was provided, so no cost estimation.
	if strings.Contains(out, "cost_estimated") {
		t.Errorf("did not expect cost_estimated when usage present:\n%s", out)
	}
}

func TestCovWriteAnthropicStreamEmptyAndEstimate(t *testing.T) {
	// Empty input: finish() must still emit a complete message with generated id.
	var buf bytes.Buffer
	writeAnthropicStream(&buf, strings.NewReader(""), "")
	out := buf.String()
	if !strings.Contains(out, "event: message_start") || !strings.Contains(out, "event: message_stop") {
		t.Errorf("expected start/stop events for empty stream, got:\n%s", out)
	}

	// No usage but text content: estimate tokens and mark cost_estimated.
	input := `data: {"id":"","choices":[{"delta":{"content":"你好世界"}}]}` + "\n" + `data: [DONE]`
	buf.Reset()
	writeAnthropicStream(&buf, strings.NewReader(input), "m")
	out = buf.String()
	if !strings.Contains(out, "cost_estimated") {
		t.Errorf("expected cost_estimated from local estimation:\n%s", out)
	}
}

func TestCovWriteAnthropicStreamToolIDGenerated(t *testing.T) {
	// tool_call without id → generated id starts with toolu_.
	input := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"f"}}]}}]}` + "\n" + `data: [DONE]`
	var buf bytes.Buffer
	writeAnthropicStream(&buf, strings.NewReader(input), "m")
	if !strings.Contains(buf.String(), "toolu_") {
		t.Errorf("expected generated toolu_ id, got:\n%s", buf.String())
	}
}

func TestCovWriteResponsesStreamUsage(t *testing.T) {
	input := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"Hi"}}]}`,
		`data: {"usage":{"prompt_tokens":2,"completion_tokens":3}}`,
		`data:`,
		`event: x`,
		`data: [DONE]`,
	}, "\n")
	var buf bytes.Buffer
	writeResponsesStream(&buf, strings.NewReader(input), "gpt-4o")
	out := buf.String()
	if !strings.Contains(out, "event: response.created") {
		t.Errorf("missing response.created:\n%s", out)
	}
	if !strings.Contains(out, "response.output_text.delta") {
		t.Errorf("missing output_text delta:\n%s", out)
	}
	if !strings.Contains(out, "response.completed") {
		t.Errorf("missing response.completed:\n%s", out)
	}
	if strings.Contains(out, "cost_estimated") {
		t.Errorf("did not expect estimation when usage provided:\n%s", out)
	}
}

func TestCovWriteResponsesStreamEstimate(t *testing.T) {
	input := `data: {"choices":[{"delta":{"content":"hello there friend"}}]}` + "\n" + "data: [DONE]"
	var buf bytes.Buffer
	writeResponsesStream(&buf, strings.NewReader(input), "m")
	if !strings.Contains(buf.String(), "cost_estimated") {
		t.Errorf("expected local token estimation:\n%s", buf.String())
	}
}

func TestCovConvertStreamToSource(t *testing.T) {
	// OpenAI Chat passthrough.
	rc := ConvertStreamToSource(strings.NewReader("raw"), FormatOpenAIChat, "m")
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "raw" {
		t.Errorf("expected raw passthrough, got %q", data)
	}

	// Anthropic conversion.
	sse := `data: {"choices":[{"delta":{"content":"Hi"}}]}` + "\n" + "data: [DONE]"
	rc = ConvertStreamToSource(strings.NewReader(sse), FormatAnthropic, "m")
	data, _ = io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(data), "message_start") {
		t.Errorf("expected anthropic stream, got:\n%s", data)
	}

	// Responses conversion.
	rc = ConvertStreamToSource(strings.NewReader(sse), FormatOpenAIResponses, "m")
	data, _ = io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(data), "response.created") {
		t.Errorf("expected responses stream, got:\n%s", data)
	}

	// Default: raw copy.
	rc = ConvertStreamToSource(strings.NewReader("abc"), FormatGemini, "m")
	data, _ = io.ReadAll(rc)
	rc.Close()
	if string(data) != "abc" {
		t.Errorf("expected raw copy, got %q", data)
	}
}

func TestCovEstimateTokensAndToFloat(t *testing.T) {
	if EstimateTokens("") != 0 {
		t.Error("empty should be 0")
	}
	if got := EstimateTokens("hello"); got != 2 {
		t.Errorf("hello => %d want 2", got)
	}
	if got := EstimateTokens("你好"); got != 2 {
		t.Errorf("CJK => %d want 2", got)
	}
	if toFloat(float64(1.5)) != 1.5 || toFloat(int64(2)) != 2 || toFloat(3) != 3 || toFloat("x") != 0 {
		t.Error("toFloat conversions wrong")
	}
}

// --- gemini.go ---

func TestCovParseGeminiPathVariants(t *testing.T) {
	cases := []struct{ path, model, action string }{
		{"/no/marker", "", ""},
		{"/models/", "", ""},
		{"/models/gemini-pro/", "gemini-pro", ""},
	}
	for _, tc := range cases {
		m, a := ParseGeminiPath(tc.path)
		if m != tc.model || a != tc.action {
			t.Errorf("ParseGeminiPath(%q)=(%q,%q) want (%q,%q)", tc.path, m, a, tc.model, tc.action)
		}
	}
}

func TestCovGeminiTranslatorMatchSource(t *testing.T) {
	if !(GeminiTranslator{}).Match(map[string]any{"contents": []any{}}) {
		t.Error("expected match with contents")
	}
	if (GeminiTranslator{}).Match(map[string]any{}) {
		t.Error("expected no match without contents")
	}
	if (GeminiTranslator{}).SourceFormat() != FormatGemini {
		t.Error("wrong source format")
	}
}

func TestCovGeminiToCanonicalErrors(t *testing.T) {
	if _, err := (GeminiTranslator{}).ToCanonical(map[string]any{}); err == nil {
		t.Error("expected model required error")
	}
	if _, err := (GeminiTranslator{}).ToCanonical(map[string]any{"model": "m"}); err == nil {
		t.Error("expected contents required error")
	}
	// modelName fallback works.
	req, err := (GeminiTranslator{}).ToCanonical(map[string]any{
		"modelName": "m2",
		"contents":  []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "hi"}}}},
	})
	if err != nil {
		t.Fatalf("modelName fallback: %v", err)
	}
	if req.Model != "m2" {
		t.Errorf("expected m2, got %q", req.Model)
	}
}

func TestCovGeminiToCanonicalBranches(t *testing.T) {
	body := map[string]any{
		"model": "gemini",
		"contents": []any{
			"not-a-map",                    // item not a map → continue
			map[string]any{"role": "user"}, // no parts → continue
			map[string]any{
				"role": "model",
				"parts": []any{
					"not-a-map",                // part not a map
					map[string]any{"text": ""}, // empty text
					map[string]any{"text": "hello"},
					map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "AAA"}},
					map[string]any{"functionCall": "not-a-map"},                // functionCall not map
					map[string]any{"functionCall": map[string]any{"name": ""}}, // empty name
					map[string]any{"functionCall": map[string]any{"name": "f", "args": map[string]any{"x": 1}}},
					map[string]any{"functionResponse": "not-a-map"},
					map[string]any{"functionResponse": map[string]any{"name": "f", "response": map[string]any{"ok": true}}},
				},
			},
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"text": "plain"}},
			},
			map[string]any{
				"role":  "user",
				"parts": []any{map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "AAA"}}},
			},
		},
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": "sys"}}},
		"generationConfig":  map[string]any{"stream": true},
	}
	req, err := (GeminiTranslator{}).ToCanonical(body)
	if err != nil {
		t.Fatalf("ToCanonical: %v", err)
	}
	if !req.Stream {
		t.Error("expected stream true")
	}
	if req.Messages[0]["role"] != "system" {
		t.Errorf("expected system message first, got %v", req.Messages[0]["role"])
	}
	// plain single text stays a string.
	foundPlain := false
	for _, m := range req.Messages {
		if m["content"] == "plain" {
			foundPlain = true
		}
	}
	if !foundPlain {
		t.Error("expected plain text message preserved as string")
	}
}

func TestCovGeminiToCanonicalSystemInstructionBranches(t *testing.T) {
	// systemInstruction without parts.
	req, err := (GeminiTranslator{}).ToCanonical(map[string]any{
		"model":             "m",
		"contents":          []any{map[string]any{"parts": []any{map[string]any{"text": "hi"}}}},
		"systemInstruction": map[string]any{"parts": []any{}},
	})
	if err != nil {
		t.Fatalf("ToCanonical: %v", err)
	}
	if len(req.Messages) != 1 {
		t.Errorf("expected no system message, got %d", len(req.Messages))
	}
}

func TestCovCanonicalToGeminiBranches(t *testing.T) {
	req := &CanonicalRequest{
		Model:  "gemini",
		Stream: true,
		Messages: []map[string]any{
			{"role": "system", "content": "sys-str"},
			{"role": "system", "content": []any{map[string]any{"text": "sys-block"}, map[string]any{"text": ""}, "not-a-map"}},
			{"role": "system", "content": 123}, // non-string, non-array → ignored
			{"role": "assistant", "content": "hi", "tool_calls": []any{
				"not-a-map",
				map[string]any{"function": map[string]any{"name": ""}},
				map[string]any{"id": "c1", "function": map[string]any{"name": "f", "arguments": map[string]any{"a": 1}}},
			}},
			{"role": "tool", "tool_call_id": "c1", "content": "res"},
			{"role": "tool", "name": "direct", "content": []any{"x"}},
			{"role": "tool", "content": map[string]any{"k": "v"}},
			{"role": "tool", "content": 42},
			{"role": "user", "content": ""}, // empty content → no parts
		},
		Extra: map[string]any{"temperature": 0.5},
	}
	out := CanonicalToGemini(req)
	contents, _ := out["contents"].([]map[string]any)
	if len(contents) == 0 {
		t.Fatal("expected contents")
	}
	if out["temperature"] != 0.5 {
		t.Errorf("expected extra merged, got %v", out["temperature"])
	}
	if _, ok := out["systemInstruction"]; !ok {
		t.Error("expected systemInstruction")
	}
	gen, _ := out["generationConfig"].(map[string]any)
	if gen["stream"] != true {
		t.Errorf("expected stream config, got %v", out["generationConfig"])
	}
}

func TestCovGeminiHelpers(t *testing.T) {
	// geminiFunctionResponsePayload
	if geminiFunctionResponsePayload("s")["output"] != "s" {
		t.Error("string payload")
	}
	if geminiFunctionResponsePayload([]any{1})["output"] == nil {
		t.Error("array payload")
	}
	if _, ok := geminiFunctionResponsePayload(42)["output"]; ok {
		t.Error("default payload should be empty map")
	}
	m := map[string]any{"a": 1}
	if geminiFunctionResponsePayload(m)["a"] != 1 {
		t.Error("map payload")
	}

	// parseToolArguments
	if parseToolArguments(map[string]any{"a": 1})["a"] != 1 {
		t.Error("map args")
	}
	if len(parseToolArguments("  ")) != 0 {
		t.Error("empty args")
	}
	if parseToolArguments(`{"a":1}`)["a"] != float64(1) {
		t.Error("valid json args")
	}
	if parseToolArguments("bad")["raw"] != "bad" {
		t.Error("invalid json args")
	}
	if len(parseToolArguments(42)) != 0 {
		t.Error("default args")
	}

	// onlyFunctionResponses
	if onlyFunctionResponses(map[string]any{}) {
		t.Error("no parts should be false")
	}
	if onlyFunctionResponses(map[string]any{"parts": []map[string]any{{"text": "x"}}}) {
		t.Error("non functionResponse should be false")
	}
	if !onlyFunctionResponses(map[string]any{"parts": []map[string]any{{"functionResponse": map[string]any{}}}}) {
		t.Error("all functionResponse should be true")
	}

	// openAIRoleToGemini
	if openAIRoleToGemini("system") != "user" || openAIRoleToGemini("assistant") != "model" || openAIRoleToGemini("x") != "user" {
		t.Error("role mapping wrong")
	}
}

func TestCovOpenAIContentToGeminiParts(t *testing.T) {
	if openAIContentToGeminiParts("") != nil {
		t.Error("empty string should be nil")
	}
	if parts := openAIContentToGeminiParts("hi"); len(parts) != 1 || parts[0]["text"] != "hi" {
		t.Errorf("string content: %v", parts)
	}
	if openAIContentToGeminiParts(42) != nil {
		t.Error("default should be nil")
	}
	parts := openAIContentToGeminiParts([]any{
		"not-a-map",
		map[string]any{"type": "text"},
		map[string]any{"type": "", "text": "t"},
		map[string]any{"type": "image_url", "image_url": "not-a-map"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "http://x"}},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
	})
	// Only the {"type":"","text":"t"} item yields a part; data URI images are not parsed.
	if len(parts) != 1 || parts[0]["text"] != "t" {
		t.Fatalf("expected 1 text part, got %d: %v", len(parts), parts)
	}
}

// --- passthrough.go ---

func TestCovShouldPassthrough(t *testing.T) {
	cases := []struct {
		format Format
		prov   string
		want   bool
	}{
		{FormatOpenAIChat, "openai", true},
		{FormatOpenAIChat, "unknown", false},
		{FormatOpenAIResponses, "deepseek", true},
		{FormatGemini, "gemini", true},
		{FormatGemini, "openai", false},
		{FormatVertexAI, "vertex-ai", true},
		{FormatVertexAI, "gemini", false},
		{FormatAnthropic, "openai", false},
	}
	for _, tc := range cases {
		if got := ShouldPassthrough(tc.format, tc.prov); got != tc.want {
			t.Errorf("ShouldPassthrough(%q,%q)=%v want %v", tc.format, tc.prov, got, tc.want)
		}
	}
	body := map[string]any{"a": 1}
	if PassthroughBody(body)["a"] != 1 {
		t.Error("PassthroughBody should return same body")
	}
}

// --- reasoning_inject.go ---

func TestCovNeedsReasoningContent(t *testing.T) {
	if !NeedsReasoningContent("deepseek", "") {
		t.Error("provider match")
	}
	if !NeedsReasoningContent("other", "deepseek-r1") {
		t.Error("model contains key")
	}
	if !NeedsReasoningContent("other", "my-deepseek-reasoner") {
		t.Error("explicit substring")
	}
	if NeedsReasoningContent("other", "gpt-4") {
		t.Error("should not need reasoning")
	}
}

func TestCovInjectReasoningPlaceholder(t *testing.T) {
	if got := InjectReasoningPlaceholder(nil); got != nil {
		t.Error("nil stays nil")
	}
	msgs := []map[string]any{{"role": "user", "content": "hi"}}
	if got := InjectReasoningPlaceholder(msgs); len(got) != 1 {
		t.Error("non-assistant unchanged")
	}
	msgs = []map[string]any{{"role": "assistant", "content": "hi", "reasoning_content": "r"}}
	InjectReasoningPlaceholder(msgs)
	if msgs[0]["reasoning_content"] != "r" {
		t.Error("existing reasoning unchanged")
	}
	msgs = []map[string]any{{"role": "assistant", "content": ""}}
	InjectReasoningPlaceholder(msgs)
	if _, ok := msgs[0]["reasoning_content"]; !ok {
		t.Error("expected reasoning placeholder")
	}
	msgs = []map[string]any{{"role": "assistant", "content": "text"}}
	InjectReasoningPlaceholder(msgs)
	if _, ok := msgs[0]["reasoning_content"]; ok {
		t.Error("non-empty content should not add placeholder")
	}
}

func TestCovExtractReasoningFromResponse(t *testing.T) {
	// no choices
	_, body := ExtractReasoningFromResponse(map[string]any{})
	if len(body) != 0 {
		t.Error("expected empty clean body")
	}
	// choices empty
	ExtractReasoningFromResponse(map[string]any{"choices": []interface{}{}})
	// choice not map
	ExtractReasoningFromResponse(map[string]any{"choices": []interface{}{"x"}})
	// message not map
	ExtractReasoningFromResponse(map[string]any{"choices": []interface{}{map[string]any{"message": "x"}}})
	// no reasoning_content
	ExtractReasoningFromResponse(map[string]any{"choices": []interface{}{map[string]any{"message": map[string]any{"content": "c"}}}})
	// empty reasoning_content
	ExtractReasoningFromResponse(map[string]any{"choices": []interface{}{map[string]any{"message": map[string]any{"reasoning_content": ""}}}})
	// valid
	reasoning, clean := ExtractReasoningFromResponse(map[string]any{
		"id": "x",
		"choices": []interface{}{
			map[string]any{"message": map[string]any{"reasoning_content": "R", "content": "C"}},
		},
	})
	if reasoning != "R" {
		t.Errorf("expected R, got %q", reasoning)
	}
	choices := clean["choices"].([]interface{})
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	if _, ok := msg["reasoning_content"]; ok {
		t.Error("reasoning_content should be removed from clean body")
	}
}

func TestCovMergeReasoningIntoContent(t *testing.T) {
	body := map[string]any{"id": "x"}
	if out := MergeReasoningIntoContent(body, ""); out["id"] != "x" {
		t.Error("empty reasoning returns body")
	}
	// no choices
	MergeReasoningIntoContent(map[string]any{}, "r")
	// choice not map
	MergeReasoningIntoContent(map[string]any{"choices": []interface{}{"x"}}, "r")
	// message not map
	MergeReasoningIntoContent(map[string]any{"choices": []interface{}{map[string]any{"message": "x"}}}, "r")
	// valid merge
	out := MergeReasoningIntoContent(map[string]any{
		"choices": []interface{}{map[string]any{"message": map[string]any{"content": "C"}}},
	}, "R")
	msg := out["choices"].([]interface{})[0].(map[string]any)["message"].(map[string]any)
	if !strings.Contains(msg["content"].(string), "<think>") {
		t.Errorf("expected think block, got %v", msg["content"])
	}
}

func TestCovProcessReasoningSSEStream(t *testing.T) {
	input := strings.Join([]string{
		"event: ping",
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"R1"}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"R2","content":"C"}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"R3"}}]}`,
		"",
		`data: {"choices":[{"delta":{"content":"D"}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"R4","role":"assistant"}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"R5","foo":"bar"}}]}`,
		"",
		`data: {"choices":[]}`,
		"",
		`data: {"choices":[{}]}`,
		"",
		`data: {}`,
		"",
		`data: notjson`,
		"",
		`data: [DONE]`,
		"",
		"",
	}, "\n")

	var buf bytes.Buffer
	if err := ProcessReasoningSSEStream(strings.NewReader(input), &buf); err != nil {
		t.Fatalf("ProcessReasoningSSEStream: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "event: ping") {
		t.Error("non-data event should pass through")
	}
	// Merged chunk is re-marshaled, so "<think>" appears JSON-escaped; matching "think" suffices.
	if !strings.Contains(out, "think") {
		t.Error("expected merged think block in output")
	}
	if !strings.Contains(out, "data: notjson") {
		t.Error("invalid json should pass through")
	}
	if !strings.Contains(out, "data: [DONE]") {
		t.Error("[DONE] should pass through")
	}
}

// --- registry.go ---

func TestCovRegistryOperations(t *testing.T) {
	r := &Registry{entries: make(map[Format]map[Format]*registryEntry)}

	r.RegisterTransform(FormatOpenAIChat, FormatAnthropic,
		func(body map[string]any) (*CanonicalRequest, error) {
			return &CanonicalRequest{Model: "m"}, nil
		},
		func(resp map[string]any, sf Format) (map[string]any, error) {
			return map[string]any{"converted": true}, nil
		},
	)
	r.RegisterTokenTransform(FormatOpenAIChat, FormatAnthropic, func(usage map[string]any) map[string]any {
		return map[string]any{"tok": 1}
	})
	// Register token transform on an existing entry.
	r.RegisterTokenTransform(FormatOpenAIChat, FormatAnthropic, func(usage map[string]any) map[string]any {
		return map[string]any{"tok": 2}
	})
	// Register token transform creating a new entry.
	r.RegisterTokenTransform(FormatGemini, FormatAnthropic, func(usage map[string]any) map[string]any {
		return map[string]any{"tok": 3}
	})

	// TransformRequest success.
	req, err := r.TransformRequest(map[string]any{}, FormatOpenAIChat, FormatAnthropic)
	if err != nil || req.Model != "m" {
		t.Fatalf("TransformRequest: %v %v", req, err)
	}
	// Missing source.
	if _, err := r.TransformRequest(map[string]any{}, FormatVertexAI, FormatAnthropic); err == nil {
		t.Error("expected no-source error")
	}
	// Missing target request.
	if _, err := r.TransformRequest(map[string]any{}, FormatOpenAIChat, FormatGemini); err == nil {
		t.Error("expected no-target error")
	}

	// TransformResponse same format.
	if out, err := r.TransformResponse(map[string]any{"a": 1}, FormatAnthropic, FormatAnthropic); err != nil || out["a"] != 1 {
		t.Error("same-format response passthrough")
	}
	// Missing source.
	if _, err := r.TransformResponse(map[string]any{}, FormatVertexAI, FormatAnthropic); err != nil {
		t.Error("missing source passes through")
	}
	// Missing target response.
	if _, err := r.TransformResponse(map[string]any{}, FormatGemini, FormatAnthropic); err != nil {
		t.Error("missing target response passes through")
	}
	// Success.
	out, err := r.TransformResponse(map[string]any{}, FormatOpenAIChat, FormatAnthropic)
	if err != nil || out["converted"] != true {
		t.Errorf("response transform: %v %v", out, err)
	}

	// TransformTokenCount.
	if u := r.TransformTokenCount(map[string]any{}, FormatAnthropic, FormatAnthropic); u == nil {
		t.Error("same format token passthrough")
	}
	if u := r.TransformTokenCount(map[string]any{}, FormatVertexAI, FormatAnthropic); u == nil {
		t.Error("missing source token passthrough")
	}
	if u := r.TransformTokenCount(map[string]any{}, FormatOpenAIChat, FormatGemini); u == nil {
		t.Error("missing target token passthrough")
	}
	if u := r.TransformTokenCount(map[string]any{}, FormatOpenAIChat, FormatAnthropic); u["tok"] != 2 {
		t.Errorf("expected last registered token transform, got %v", u)
	}
}

func TestCovRegistryMatchersAndPassthrough(t *testing.T) {
	r := &Registry{entries: make(map[Format]map[Format]*registryEntry)}
	if _, err := r.DetectFormat(map[string]any{}); err == nil {
		t.Error("expected error with no matchers")
	}
	r.AddMatcher(openAIChatTranslator{})
	if f, err := r.DetectFormat(map[string]any{"messages": []any{}}); err != nil || f != FormatOpenAIChat {
		t.Errorf("DetectFormat=%v err=%v", f, err)
	}

	// passthroughToCanonical: model required.
	if _, err := r.passthroughToCanonical(map[string]any{}, FormatOpenAIChat); err == nil {
		t.Error("expected model required")
	}
	// messages present.
	req, err := r.passthroughToCanonical(map[string]any{
		"model":    "m",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"stream":   true,
	}, FormatOpenAIChat)
	if err != nil || !req.Stream {
		t.Fatalf("passthrough messages: %v", err)
	}
	// input fallback.
	req, err = r.passthroughToCanonical(map[string]any{
		"model": "m",
		"input": []any{map[string]any{"role": "user", "content": "hi"}},
	}, FormatOpenAIResponses)
	if err != nil || len(req.Messages) != 1 {
		t.Fatalf("passthrough input: %v", err)
	}
	// input present but no valid maps → empty error.
	if _, err := r.passthroughToCanonical(map[string]any{
		"model": "m",
		"input": []any{"str"},
	}, FormatOpenAIResponses); err == nil {
		t.Error("expected messages/input is empty")
	}
	// no messages and input not array → original err.
	if _, err := r.passthroughToCanonical(map[string]any{
		"model": "m",
		"input": "not-array",
	}, FormatOpenAIResponses); err == nil {
		t.Error("expected messages must be an array error")
	}
}

func TestCovResponseTransformHelpers(t *testing.T) {
	// Anthropic → OpenAI.
	out, err := transformAnthropicResponseToOpenAI(map[string]any{
		"id":          "a1",
		"model":       "claude",
		"stop_reason": "end_turn",
		"content":     []interface{}{map[string]any{"type": "text", "text": "hi"}, map[string]any{"type": "tool_use", "id": "toolu_1", "name": "lookup", "input": map[string]any{}}},
		"usage":       map[string]any{"input_tokens": float64(3), "output_tokens": float64(4)},
	})
	if err != nil {
		t.Fatalf("transformAnthropicResponseToOpenAI failed: %v", err)
	}
	if out["object"] != "chat.completion" {
		t.Errorf("expected chat.completion, got %v", out["object"])
	}
	// The transform now goes through a JSON round-trip, so nested values are
	// []any / map[string]any rather than []map[string]any.
	choices := out["choices"].([]any)
	if choices[0].(map[string]any)["message"].(map[string]any)["content"] != "hi" {
		t.Error("expected text content")
	}
	// Without content array.
	transformAnthropicResponseToOpenAI(map[string]any{})

	// OpenAI → Anthropic.
	out, err = transformOpenAIResponseToAnthropic(map[string]any{
		"id":    "o1",
		"model": "gpt",
		"choices": []interface{}{
			map[string]any{
				"message":       map[string]any{"content": "hello"},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]any{"prompt_tokens": float64(5), "completion_tokens": float64(6)},
	})
	if err != nil {
		t.Fatalf("transformOpenAIResponseToAnthropic failed: %v", err)
	}
	if out["type"] != "message" {
		t.Errorf("expected message type, got %v", out["type"])
	}
	// Without choices.
	transformOpenAIResponseToAnthropic(map[string]any{})

	// Gemini → OpenAI.
	out = transformGeminiResponseToOpenAI(map[string]any{
		"candidates": []interface{}{
			map[string]any{
				"content":      map[string]any{"parts": []interface{}{map[string]any{"text": "hi"}, "x"}},
				"finishReason": "STOP",
			},
		},
	})
	if out["object"] != "chat.completion" {
		t.Error("expected chat.completion")
	}
	// Without candidates.
	transformGeminiResponseToOpenAI(map[string]any{})

	// Anthropic tokens → OpenAI, with cache fields.
	tok := transformAnthropicTokensToOpenAI(map[string]any{
		"input_tokens":                float64(1),
		"output_tokens":               float64(2),
		"cache_read_input_tokens":     float64(3),
		"cache_creation_input_tokens": float64(4),
	})
	if tok["total_tokens"] != int64(3) {
		t.Errorf("expected total 3, got %v", tok["total_tokens"])
	}
	if tok["cache_creation_tokens"] != int64(4) {
		t.Errorf("expected cache_creation_tokens 4, got %v", tok["cache_creation_tokens"])
	}

	// OpenAI tokens → Anthropic with prompt details.
	atok := transformOpenAITokensToAnthropic(map[string]any{
		"prompt_tokens":         float64(7),
		"completion_tokens":     float64(8),
		"prompt_tokens_details": map[string]any{"cached_tokens": float64(2)},
	})
	if atok["input_tokens"] != int64(7) || atok["cache_read_input_tokens"] != int64(2) {
		t.Errorf("unexpected anthropic tokens: %v", atok)
	}
}

func TestCovAnthropicTranslatorDirect(t *testing.T) {
	if !(anthropicTranslator{}).Match(map[string]any{"messages": []any{}, "model": "claude-3"}) {
		t.Error("expected claude match")
	}
	if (anthropicTranslator{}).Match(map[string]any{"messages": []any{}, "model": "gpt-4o"}) {
		t.Error("expected no match for non-claude without max_tokens")
	}
	if !(anthropicTranslator{}).Match(map[string]any{"messages": []any{}, "max_tokens": float64(1)}) {
		t.Error("expected match with max_tokens")
	}
	if (anthropicTranslator{}).SourceFormat() != FormatAnthropic {
		t.Error("wrong source format")
	}
	req, err := (anthropicTranslator{}).ToCanonical(map[string]any{
		"model":    "claude-3",
		"system":   "sys",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"stream":   true,
	})
	if err != nil {
		t.Fatalf("anthropic ToCanonical: %v", err)
	}
	if req.Messages[0]["role"] != "system" {
		t.Error("expected system message prepended")
	}
	if !req.Stream {
		t.Error("expected stream")
	}
	if _, err := (anthropicTranslator{}).ToCanonical(map[string]any{}); err == nil {
		t.Error("expected model required")
	}
	if _, err := (anthropicTranslator{}).ToCanonical(map[string]any{"model": "m", "messages": "bad"}); err == nil {
		t.Error("expected messages array error")
	}
}

func TestCovPassthroughTranslator(t *testing.T) {
	if !(passthroughTranslator{}).Match(map[string]any{"model": "m"}) {
		t.Error("expected match")
	}
	if (passthroughTranslator{}).SourceFormat() != FormatPassthrough {
		t.Error("wrong source format")
	}
	req, err := (passthroughTranslator{}).ToCanonical(map[string]any{
		"model":    "m",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if err != nil || req.SourceFormat != FormatPassthrough {
		t.Fatalf("passthrough ToCanonical: %v", err)
	}
	if _, err := (passthroughTranslator{}).ToCanonical(map[string]any{}); err == nil {
		t.Error("expected model required")
	}
	// input fallback success.
	req, err = (passthroughTranslator{}).ToCanonical(map[string]any{
		"model": "m",
		"input": []any{map[string]any{"role": "user", "content": "hi"}},
	})
	if err != nil || len(req.Messages) != 1 {
		t.Fatalf("passthrough input fallback: %v", err)
	}
	// input with no valid maps.
	if _, err := (passthroughTranslator{}).ToCanonical(map[string]any{"model": "m", "input": []any{"x"}}); err == nil {
		t.Error("expected no messages error")
	}
	// no messages and input not array.
	if _, err := (passthroughTranslator{}).ToCanonical(map[string]any{"model": "m", "input": "x"}); err == nil {
		t.Error("expected original error")
	}
}

func TestCovSummaryConfig(t *testing.T) {
	// Anthropic thinking with budget.
	cfg := ExtractSummaryConfig(map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": float64(100)}})
	if cfg == nil || !cfg.Enabled || cfg.SummaryToken != 100 {
		t.Fatalf("unexpected anthropic config: %+v", cfg)
	}
	// Anthropic thinking without budget.
	cfg = ExtractSummaryConfig(map[string]any{"thinking": map[string]any{"type": "enabled"}})
	if cfg == nil || cfg.SummaryToken != 0 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	// reasoning_effort.
	cfg = ExtractSummaryConfig(map[string]any{"reasoning_effort": "high"})
	if cfg == nil || !cfg.Enabled {
		t.Fatalf("unexpected effort config: %+v", cfg)
	}
	// none.
	if ExtractSummaryConfig(map[string]any{}) != nil {
		t.Error("expected nil config")
	}

	// Apply to Anthropic.
	body := map[string]any{}
	ApplySummaryConfig(body, nil, FormatAnthropic)
	if len(body) != 0 {
		t.Error("nil cfg should be no-op")
	}
	ApplySummaryConfig(body, &SummaryConfig{Enabled: false}, FormatAnthropic)
	if len(body) != 0 {
		t.Error("disabled cfg should be no-op")
	}
	ApplySummaryConfig(body, &SummaryConfig{Enabled: true, SummaryToken: 50}, FormatAnthropic)
	thinking := body["thinking"].(map[string]any)
	if thinking["budget_tokens"] != 50 {
		t.Errorf("expected budget 50, got %v", thinking["budget_tokens"])
	}
	// Anthropic without budget.
	body = map[string]any{}
	ApplySummaryConfig(body, &SummaryConfig{Enabled: true}, FormatAnthropic)
	if _, ok := body["thinking"].(map[string]any)["budget_tokens"]; ok {
		t.Error("did not expect budget_tokens")
	}
	// OpenAI without existing effort.
	body = map[string]any{}
	ApplySummaryConfig(body, &SummaryConfig{Enabled: true}, FormatOpenAIChat)
	if body["reasoning_effort"] != "medium" {
		t.Errorf("expected medium, got %v", body["reasoning_effort"])
	}
	// OpenAI with existing effort preserved.
	body = map[string]any{"reasoning_effort": "low"}
	ApplySummaryConfig(body, &SummaryConfig{Enabled: true}, FormatOpenAIResponses)
	if body["reasoning_effort"] != "low" {
		t.Errorf("existing effort overwritten: %v", body["reasoning_effort"])
	}
}

func TestCovToJSONFromJSON(t *testing.T) {
	data, err := ToJSON(map[string]any{"a": 1})
	if err != nil {
		t.Fatalf("ToJSON: %v", err)
	}
	body, err := FromJSON(data)
	if err != nil || body["a"] != float64(1) {
		t.Fatalf("FromJSON: %v %v", body, err)
	}
	if _, err := FromJSON([]byte("{bad")); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

// --- responses.go ---

func TestCovResponsesParsing(t *testing.T) {
	if IsResponsesRequest(nil) {
		t.Error("nil not a responses request")
	}
	if !IsResponsesRequest(map[string]any{"input": "x"}) {
		t.Error("expected responses request")
	}
	req, err := ParseResponsesRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil || req.Model != "m" {
		t.Fatalf("ParseResponsesRequest: %v", err)
	}
	if _, err := ParseResponsesRequest([]byte("{bad")); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

// --- responses_stream.go ---

func TestCovTranslateStreamBranches(t *testing.T) {
	if _, ok := TranslateStream(""); ok {
		t.Error("empty should be false")
	}
	if _, ok := TranslateStream("hello"); ok {
		t.Error("non-data prefix should be false")
	}
	if _, ok := TranslateStream("data: {bad"); ok {
		t.Error("invalid json should be false")
	}
	if _, ok := TranslateStream(`data: {"choices":[]}`); ok {
		t.Error("no choices should be false")
	}
	if _, ok := TranslateStream(`data: {"choices":[{"delta":{"role":"assistant"}}]}`); ok {
		t.Error("no content should be false")
	}
	// Valid path already covered but assert too.
	out, ok := TranslateStream(`data: {"choices":[{"delta":{"content":"x"}}]}`)
	if !ok || !strings.Contains(out, "response.output_text.delta") {
		t.Errorf("expected output_text delta, got %q", out)
	}
}

func TestCovChatStreamUsage(t *testing.T) {
	if _, _, ok := ChatStreamUsage(map[string]any{}); ok {
		t.Error("missing usage should be false")
	}
	if _, _, ok := ChatStreamUsage(map[string]any{"usage": map[string]any{}}); ok {
		t.Error("empty usage should be false")
	}
	in, outt, ok := ChatStreamUsage(map[string]any{"usage": map[string]any{
		"prompt_tokens": float64(2), "completion_tokens": float64(3),
	}})
	if !ok || in != 2 || outt != 3 {
		t.Errorf("prompt/completion mapping wrong: %d %d %v", in, outt, ok)
	}
	in, outt, ok = ChatStreamUsage(map[string]any{"usage": map[string]any{
		"input_tokens": float64(5), "output_tokens": float64(6),
	}})
	if !ok || in != 5 || outt != 6 {
		t.Errorf("input/output mapping wrong: %d %d %v", in, outt, ok)
	}
}

func TestCovCompletedEventExEstimated(t *testing.T) {
	out := CreateResponseCompletedEventEx("m", 1, 2, true)
	if !strings.Contains(out, "cost_estimated") {
		t.Errorf("expected cost_estimated, got:\n%s", out)
	}
	out = CreateResponseCompletedEventEx("m", 1, 2, false)
	if strings.Contains(out, "cost_estimated") {
		t.Errorf("did not expect cost_estimated, got:\n%s", out)
	}
}

// --- responses_translate.go ---

func TestCovTranslateToChatCompletionsParams(t *testing.T) {
	max := 10
	temp := 0.3
	topP := 0.9
	input, _ := json.Marshal("hi")
	req := &ResponsesRequest{
		Model:           "m",
		Input:           input,
		MaxOutputTokens: &max,
		Temperature:     &temp,
		TopP:            &topP,
		Stream:          true,
		Tools:           []any{map[string]any{"type": "function"}},
	}
	chat, err := TranslateToChatCompletions(req)
	if err != nil {
		t.Fatalf("TranslateToChatCompletions: %v", err)
	}
	if chat["max_tokens"] != 10 || chat["temperature"] != 0.3 || chat["top_p"] != 0.9 || chat["stream"] != true {
		t.Errorf("parameter mapping wrong: %v", chat)
	}
	if _, ok := chat["tools"]; !ok {
		t.Error("expected tools")
	}

	// input translation error.
	bad := &ResponsesRequest{Model: "m", Input: json.RawMessage(`123`)}
	if _, err := TranslateToChatCompletions(bad); err == nil {
		t.Error("expected translate input error")
	}
}

func TestCovTranslateInputToMessages(t *testing.T) {
	if msgs, err := translateInputToMessages(nil); err != nil || msgs != nil {
		t.Errorf("nil input: %v %v", msgs, err)
	}
	// array with default role.
	msgs, err := translateInputToMessages(json.RawMessage(`[{"content":"hi"}]`))
	if err != nil || msgs[0]["role"] != "user" {
		t.Errorf("default role: %v %v", msgs, err)
	}
	// invalid input.
	if _, err := translateInputToMessages(json.RawMessage(`123`)); err == nil {
		t.Error("expected error for non-string non-array")
	}
	// empty array.
	if _, err := translateInputToMessages(json.RawMessage(`[]`)); err == nil {
		t.Error("expected error for empty array")
	}
}

func TestCovTranslateFromChatCompletionsToolCalls(t *testing.T) {
	// Tool calls with missing id and a non-map entry.
	resp, err := TranslateFromChatCompletions(map[string]any{
		"choices": []any{
			map[string]any{
				"message": map[string]any{
					"content": "",
					"tool_calls": []any{
						"not-a-map",
						map[string]any{"function": map[string]any{"name": "f", "arguments": "{}"}},
					},
				},
			},
		},
	}, "m")
	if err != nil {
		t.Fatalf("TranslateFromChatCompletions: %v", err)
	}
	// No text, 1 tool call → 1 output item.
	if len(resp.Output) != 1 {
		t.Fatalf("expected 1 output item, got %d", len(resp.Output))
	}
	if resp.Output[0].Type != "function_call" {
		t.Errorf("expected function_call, got %s", resp.Output[0].Type)
	}
	if resp.Output[0].CallID != "call_1" {
		t.Errorf("expected generated call id call_1 (index-based), got %q", resp.Output[0].CallID)
	}
	if resp.ID == "" {
		t.Error("expected generated response id")
	}

	// No choices at all → still emits an empty message item.
	resp, _ = TranslateFromChatCompletions(map[string]any{}, "m")
	if len(resp.Output) != 1 || resp.Output[0].Type != "message" {
		t.Errorf("expected empty message output, got %+v", resp.Output)
	}

	// Invalid JSON bytes.
	if _, err := TranslateFromChatCompletionsBytes([]byte("{bad"), "m"); err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestCovToAnySlice(t *testing.T) {
	if len(toAnySlice([]any{1})) != 1 {
		t.Error("[]any")
	}
	if len(toAnySlice([]map[string]any{{"a": 1}})) != 1 {
		t.Error("[]map")
	}
	if toAnySlice(42) != nil {
		t.Error("default nil")
	}
}

// --- tool_dedup.go ---

func TestCovDedupTools(t *testing.T) {
	mcp := []ToolDef{{Name: "read_file"}, {Name: "filesystem_write"}}
	builtin := []ToolDef{{Name: "read_file"}, {Name: "write_file"}, {Name: "other"}}
	out := DedupTools(mcp, builtin)
	// read_file & write_file covered → only "other" kept, plus mcp appended.
	if len(out) != 3 {
		t.Fatalf("expected 3 tools, got %d: %+v", len(out), out)
	}
	if out[0].Name != "other" {
		t.Errorf("expected 'other' first, got %q", out[0].Name)
	}
}

func TestCovDedupToolsInRequest(t *testing.T) {
	// No tools key.
	body := map[string]any{"model": "m"}
	if DedupToolsInRequest(body)["model"] != "m" {
		t.Error("body without tools unchanged")
	}
	// tools not a list.
	body = map[string]any{"tools": "x"}
	if DedupToolsInRequest(body)["tools"] != "x" {
		t.Error("non-list tools unchanged")
	}
	// empty list.
	body = map[string]any{"tools": []interface{}{}}
	if len(DedupToolsInRequest(body)["tools"].([]interface{})) != 0 {
		t.Error("empty list unchanged")
	}
	// No MCP tools → unchanged.
	body = map[string]any{"tools": []interface{}{map[string]any{"name": "read_file"}}}
	if len(DedupToolsInRequest(body)["tools"].([]interface{})) != 1 {
		t.Error("no MCP tools should leave list unchanged")
	}
	// MCP tool that covers a builtin → builtin removed.
	body = map[string]any{"tools": []interface{}{
		map[string]any{"name": "filesystem_read"},
		map[string]any{"function": map[string]any{"name": "read_file"}},
	}}
	out := DedupToolsInRequest(body)
	tools := out["tools"].([]interface{})
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool after dedup, got %d: %+v", len(tools), tools)
	}
	if toolName(tools[0].(map[string]any)) != "filesystem_read" {
		t.Errorf("expected MCP tool kept, got %+v", tools[0])
	}
	// Has MCP covering but nothing removed (plus non-map element passed through).
	body = map[string]any{"tools": []interface{}{
		map[string]any{"name": "filesystem_read"},
		map[string]any{"name": "mcp_alpha"},
		42,
	}}
	out = DedupToolsInRequest(body)
	if len(out["tools"].([]interface{})) != 3 {
		t.Errorf("expected unchanged length, got %d", len(out["tools"].([]interface{})))
	}
	// Duplicate names: only first kept; non-map kept.
	body = map[string]any{"tools": []interface{}{
		map[string]any{"name": "filesystem_read"},
		map[string]any{"name": "filesystem_read"},
		map[string]any{"name": "read_file"},
		"raw",
	}}
	out = DedupToolsInRequest(body)
	tools = out["tools"].([]interface{})
	if len(tools) != 2 {
		t.Fatalf("expected dup removed & raw kept (2), got %d: %+v", len(tools), tools)
	}
}

func TestCovToolNameAndIsMCPTool(t *testing.T) {
	if toolName(map[string]any{"name": "a"}) != "a" {
		t.Error("direct name")
	}
	if toolName(map[string]any{"function": map[string]any{"name": "b"}}) != "b" {
		t.Error("function name")
	}
	if toolName(map[string]any{}) != "" {
		t.Error("empty name")
	}

	if !isMCPTool("mcp_test") {
		t.Error("mcp_ prefix")
	}
	if isMCPTool("read_file") {
		t.Error("builtin name is not MCP")
	}
	if !isMCPTool("filesystem_read") {
		t.Error("alias is MCP")
	}
	if isMCPTool("unknown") {
		t.Error("unknown is not MCP")
	}
}

// --- translator.go ---

func TestCovParseRequestAs(t *testing.T) {
	if _, err := ParseRequestAs([]byte("{bad"), FormatAnthropic); err == nil {
		t.Error("expected invalid body error")
	}
	// Anthropic route.
	req, err := ParseRequestAs([]byte(`{"model":"claude-3","messages":[{"role":"user","content":"hi"}]}`), FormatAnthropic)
	if err != nil || req.SourceFormat != FormatAnthropic {
		t.Fatalf("anthropic route: %v", err)
	}
	// Responses route with string input.
	req, err = ParseRequestAs([]byte(`{"model":"m","input":"hi"}`), FormatOpenAIResponses)
	if err != nil || req.SourceFormat != FormatOpenAIResponses || len(req.Messages) != 1 {
		t.Fatalf("responses route: %v %v", req, err)
	}
	// OpenAI Chat route.
	req, err = ParseRequestAs([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`), FormatOpenAIChat)
	if err != nil || req.SourceFormat != FormatOpenAIChat {
		t.Fatalf("chat route: %v", err)
	}
	// Default route falls back to ParseRequest.
	req, err = ParseRequestAs([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`), FormatVertexAI)
	if err != nil || req.SourceFormat != FormatOpenAIChat {
		t.Fatalf("default route: %v", err)
	}
}

func TestCovToAnthropicMessagesTools(t *testing.T) {
	messages := []map[string]any{
		{"role": "user", "content": "question"},
		{"role": "assistant", "content": "", "tool_calls": []any{
			"not-a-map",
			map[string]any{"function": map[string]any{"name": ""}},
			map[string]any{"id": "c1", "function": map[string]any{"name": "f", "arguments": `{"a":1}`}},
			map[string]any{"id": "", "function": map[string]any{"name": "g", "arguments": "bad"}},
		}},
		{"role": "tool", "tool_call_id": "c1", "content": "result"},
		{"role": "tool", "tool_use_id": "c2", "content": []any{"x"}},
		{"role": "tool", "content": 42},
		{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": "hi"},
			map[string]any{"type": "tool_use", "id": "t"},
			map[string]any{"type": "unknown"},
			"not-a-map",
		}},
		{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "map-block"}}},
		{"role": "assistant", "content": 99},
	}
	out := ToAnthropicMessages(messages)
	if len(out) == 0 {
		t.Fatal("expected messages")
	}
	// Consecutive tool results merged into a single user message.
	var toolUserCount int
	for _, m := range out {
		if m["role"] == "user" {
			if blocks, ok := m["content"].([]map[string]any); ok {
				for _, b := range blocks {
					if b["type"] == "tool_result" {
						toolUserCount++
					}
				}
			}
		}
	}
	if toolUserCount != 3 {
		t.Errorf("expected 3 tool_result blocks, got %d", toolUserCount)
	}
}

func TestCovAnthropicHelperBranches(t *testing.T) {
	// anthropicAssistantBlocks default type.
	if blocks := anthropicAssistantBlocks(123); len(blocks) != 0 {
		t.Errorf("expected no blocks for int, got %v", blocks)
	}
	// normalizeAnthropicBlock tool_use preserved.
	if blocks := normalizeAnthropicBlock(map[string]any{"type": "tool_use", "id": "x"}); len(blocks) != 1 || blocks[0]["type"] != "tool_use" {
		t.Errorf("tool_use block should be kept, got %v", blocks)
	}
	// normalizeAnthropicBlock empty text.
	if blocks := normalizeAnthropicBlock(map[string]any{"type": "text", "text": "  "}); blocks != nil {
		t.Errorf("empty text should be nil, got %v", blocks)
	}
	// normalizeAnthropicBlock unknown type.
	if blocks := normalizeAnthropicBlock(map[string]any{"type": "video"}); blocks != nil {
		t.Errorf("unknown type should be nil, got %v", blocks)
	}

	// anthropicToolResultContent variants.
	if anthropicToolResultContent(nil) != "" {
		t.Error("nil content")
	}
	if anthropicToolResultContent("s") != "s" {
		t.Error("string content")
	}
	if _, ok := anthropicToolResultContent([]any{"x"}).([]any); !ok {
		t.Error("[]any content")
	}
	if _, ok := anthropicToolResultContent([]map[string]any{{"a": 1}}).([]map[string]any); !ok {
		t.Error("[]map content")
	}
	if anthropicToolResultContent(12) != "12" {
		t.Error("default content should marshal")
	}

	// parseAnthropicToolInput variants.
	if len(parseAnthropicToolInput("").(map[string]any)) != 0 {
		t.Error("empty args")
	}
	if len(parseAnthropicToolInput("null").(map[string]any)) != 0 {
		t.Error("null args")
	}
	if parseAnthropicToolInput(`{"a":1}`).(map[string]any)["a"] != float64(1) {
		t.Error("valid args")
	}
	if len(parseAnthropicToolInput("bad").(map[string]any)) != 0 {
		t.Error("invalid args fallback")
	}

	// firstNonEmptyString variants.
	if firstNonEmptyString(42, "", "x") != "x" {
		t.Error("firstNonEmptyString")
	}
	if firstNonEmptyString(42) != "" {
		t.Error("firstNonEmptyString none")
	}

	// normalizeAnthropicContent array with non-map item.
	if normalizeAnthropicContent([]any{"not-a-map", map[string]any{"type": "text", "text": "ok"}}) == nil {
		t.Error("expected remaining block")
	}
}

func TestCovOpenAIRoleAndAsBoolCollectExtra(t *testing.T) {
	if asBool(true) != true || asBool("x") != false {
		t.Error("asBool wrong")
	}
	extra := collectExtra(map[string]any{"a": 1, "b": 2}, "a")
	if _, ok := extra["a"]; ok || extra["b"] != 2 {
		t.Errorf("collectExtra wrong: %v", extra)
	}
}

// --- vertex.go ---

func TestCovVertexTranslator(t *testing.T) {
	if !(VertexTranslator{}).Match(map[string]any{"instances": []any{}}) {
		t.Error("instances match")
	}
	if !(VertexTranslator{}).Match(map[string]any{"endpoint": "e"}) {
		t.Error("endpoint match")
	}
	if (VertexTranslator{}).Match(map[string]any{}) {
		t.Error("no match")
	}
	if (VertexTranslator{}).SourceFormat() != FormatVertexAI {
		t.Error("wrong source format")
	}
	if _, err := (VertexTranslator{}).ToCanonical(map[string]any{}); err == nil {
		t.Error("expected model/endpoint required")
	}
	// endpoint fallback + no instances.
	req, err := (VertexTranslator{}).ToCanonical(map[string]any{"endpoint": "e"})
	if err != nil || req.Model != "e" || req.Messages == nil {
		t.Fatalf("endpoint fallback: %v %+v", err, req)
	}
	// instances with messages.
	req, err = (VertexTranslator{}).ToCanonical(map[string]any{
		"model": "m",
		"instances": []any{
			map[string]any{"messages": []any{map[string]any{"role": "user", "content": "hi"}}},
		},
	})
	if err != nil || len(req.Messages) != 1 {
		t.Fatalf("instances messages: %v %+v", err, req)
	}
}

func TestCovCanonicalToVertexAI(t *testing.T) {
	// Stream true → generationConfig emptied and removed.
	out := CanonicalToVertexAI(&CanonicalRequest{
		Model:    "m",
		Stream:   true,
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	}, "proj", "loc")
	if _, ok := out["generationConfig"]; ok {
		t.Error("expected generationConfig removed when only stream")
	}
	if _, ok := out["model"]; ok {
		t.Error("expected model removed")
	}
	// Stream false → no generationConfig.
	out = CanonicalToVertexAI(&CanonicalRequest{
		Model:    "m",
		Messages: []map[string]any{{"role": "user", "content": "hi"}},
	}, "proj", "loc")
	if _, ok := out["generationConfig"]; ok {
		t.Error("unexpected generationConfig")
	}
}

func TestCovVertexURLs(t *testing.T) {
	url := BuildVertexAIURL("", "", "", "gemini")
	if !strings.Contains(url, "https://aiplatform.googleapis.com") ||
		!strings.Contains(url, "default-project") ||
		!strings.Contains(url, "us-central1") ||
		!strings.Contains(url, ":generateContent") {
		t.Errorf("default URL wrong: %s", url)
	}
	url = BuildVertexAIURL("https://example.com/", "p", "l", "m")
	if !strings.HasPrefix(url, "https://example.com/v1/") || !strings.Contains(url, "/p/") {
		t.Errorf("custom URL wrong: %s", url)
	}
	stream := BuildVertexAIStreamURL("https://x", "p", "l", "m")
	if !strings.Contains(stream, ":streamGenerateContent?alt=sse") {
		t.Errorf("stream URL wrong: %s", stream)
	}
	if vertexBaseURL("") != "https://aiplatform.googleapis.com" {
		t.Error("vertexBaseURL default")
	}
	if vertexPathSegment("", "fb") != "fb" || vertexPathSegment("v", "fb") != "v" {
		t.Error("vertexPathSegment wrong")
	}
}

func TestAnthropicFinishReason(t *testing.T) {
	cases := map[string]string{
		"end_turn":      "stop",
		"stop_sequence": "stop",
		"max_tokens":    "length",
		"tool_use":      "tool_calls",
		"weird":         "stop",
	}
	for in, want := range cases {
		if got := anthropicFinishReason(in); got != want {
			t.Errorf("anthropicFinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAnthropicToolArguments(t *testing.T) {
	cases := []struct {
		raw  json.RawMessage
		want string
	}{
		{nil, "{}"},
		{json.RawMessage("null"), "{}"},
		{json.RawMessage(`{ "a" : 1 }`), `{"a":1}`},
		{json.RawMessage(`not-json`), `not-json`},
	}
	for _, tc := range cases {
		if got := anthropicToolArguments(tc.raw); got != tc.want {
			t.Errorf("anthropicToolArguments(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
