package providers

// Codex subscription (ChatGPT OAuth) endpoint adaptation, PX-16
// iteration 16 (2026-12-20).
//
// A Codex subscription access token does not work against
// api.openai.com; it only works against the ChatGPT backend the
// official Codex CLI talks to:
//
//	POST https://chatgpt.com/backend-api/codex/responses
//
// That endpoint speaks the Responses API (not chat/completions),
// forces streaming, and expects the Codex CLI identity headers
// (originator, OpenAI-Beta, a paired User-Agent/version, and the
// ChatGPT-Account-Id taken from the id_token auth claim). Wire facts
// verified 2026-12-20 against the local sub2api clone
// (openai_gateway_service.go chatgptCodexURL / codexCLIVersion,
// openai_codex_identity.go ensureCodexIdentityHeaders,
// apicompat/chatcompletions_to_responses.go).
//
// This file translates the gateway's chat-completions-shaped
// UpstreamRequest into a Responses request and translates the
// streamed Responses events back into chat-completions chunks (or
// one aggregated chat.completion for non-streaming callers). Plain
// API-key OpenAI channels never enter this path.
//
// Translated: system/developer messages (into instructions), user
// text and image_url parts, assistant text and tool_calls, tool
// results, tools / legacy functions, tool_choice / legacy
// function_call, parallel_tool_calls, temperature/top_p (dropped
// for reasoning models, which reject them), max_tokens family,
// reasoning_effort / reasoning, response_format, service_tier,
// prompt_cache_key.
// Not translated yet (dropped, by design, until a caller needs
// them): n, stop, presence/frequency penalties, logit_bias,
// logprobs, seed, user, stream_options, modalities/audio,
// web_search_options, metadata, previous_response_id/conversation
// (incompatible with store=false), and non-text/non-image content
// parts (file, audio, refusal).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

// Provider-specific-config keys for Codex subscription channels.
// The login binding stamps both (like the Gemini project id); the
// gateway also injects the account id from the cached token after a
// refresh, so channels created before this iteration pick it up
// without a re-login.
const (
	SubscriptionVendorConfigKey = "subscription_vendor"
	SubscriptionVendorCodex     = "codex"
	CodexAccountIDConfigKey     = "chatgpt_account_id"
	// CodexResponsesURLConfigKey lets a channel point the Codex
	// backend call at an explicit URL (local reverse proxy, tests).
	CodexResponsesURLConfigKey = "codex_responses_url"
)

const (
	codexResponsesURL = "https://chatgpt.com/backend-api/codex/responses"
	codexOriginator   = "codex_cli_rs"
	codexOpenAIBeta   = "responses=experimental"
	// The upstream pairs originator with the User-Agent's first
	// segment and rejects a version header below its floor, so the
	// three values move together; bump them as one when the
	// published CLI moves.
	codexClientVersion = "0.177.3"
	codexUserAgent     = codexOriginator + "/" + codexClientVersion + " (Ubuntu 22.4.0; x86_64) xterm-256color"
	// The backend requires non-empty instructions; this is the
	// fallback when the caller sent no system/developer message.
	codexDefaultInstructions = "You are a helpful coding assistant."
)

// isCodexSubscriptionChannel reports whether this call carries a
// Codex subscription OAuth token. The login-stamped vendor marker
// or a stored account id decides it directly; for channels created
// before the marker existed, OAuth mode on an OpenAI-shaped channel
// also counts, because Codex is the only subscription login that
// lands on the OpenAI executor (Claude, Gemini, Antigravity and
// Grok have their own executors). An OAuth channel of some other
// provider type pointing at some other host is left alone.
func isCodexSubscriptionChannel(config *ProviderConfig) bool {
	if config == nil || config.CredentialMode != CredentialModeOAuth {
		return false
	}
	psc := config.ProviderSpecificConfig
	// A channel positively identified as another subscription
	// flavor is never Codex, even when it was created with an
	// OpenAI-shaped provider type (Antigravity channels can be,
	// and they carry no Codex executor of their own): the other
	// flavor's adapter claims those. This exclusion is what keeps
	// the legacy provider-type fallback below from misrouting
	// them to the ChatGPT backend.
	if vendor := strings.ToLower(strings.TrimSpace(psc[SubscriptionVendorConfigKey])); vendor != "" && vendor != SubscriptionVendorCodex {
		return false
	}
	if strings.TrimSpace(psc[AntigravityProjectConfigKey]) != "" || strings.TrimSpace(psc[CodeAssistProjectConfigKey]) != "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(psc[SubscriptionVendorConfigKey]), SubscriptionVendorCodex) {
		return true
	}
	if strings.TrimSpace(psc[CodexAccountIDConfigKey]) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(config.ProviderType)) {
	case "codex", "chatgpt", "openai":
		return true
	}
	host := ""
	if u, err := url.Parse(strings.TrimSpace(config.BaseURL)); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	switch host {
	case "api.openai.com", "chatgpt.com", "auth.openai.com":
		return true
	}
	return strings.Contains(config.BaseURL, "/backend-api/codex")
}

// codexEndpoint resolves where the Responses call goes. The
// channel's BaseURL normally names api.openai.com, which is wrong
// for a subscription token, so it is ignored in favour of the
// ChatGPT backend unless it already names the Codex backend, names
// a loopback proxy, or the channel carries an explicit override.
func codexEndpoint(config *ProviderConfig) string {
	if override := strings.TrimSpace(config.ProviderSpecificConfig[CodexResponsesURLConfigKey]); override != "" {
		return override
	}
	base := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if strings.Contains(base, "/backend-api/codex") {
		return base
	}
	if u, err := url.Parse(base); err == nil {
		switch strings.ToLower(u.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			return strings.TrimSuffix(base, "/v1") + "/backend-api/codex/responses"
		}
	}
	return codexResponsesURL
}

// codexChatCompletions serves one chat-completions-shaped request
// through the Codex backend. The backend always streams; streaming
// callers get translated chat chunks, non-streaming callers get
// one aggregated chat.completion.
func codexChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	bodyReader, contentType, err := encodeJSONBody(chatToResponsesBody(req))
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, codexEndpoint(config), bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Accept", "text/event-stream")
	applyStandardAuth(httpReq, config.APIKey)
	httpReq.Header.Set("originator", codexOriginator)
	httpReq.Header.Set("OpenAI-Beta", codexOpenAIBeta)
	httpReq.Header.Set("User-Agent", codexUserAgent)
	httpReq.Header.Set("version", codexClientVersion)
	// The account id comes from the id_token auth claim, captured at
	// login/refresh (see codex_oauth_login.go). Channels that have
	// not captured one yet simply omit the header rather than
	// sending a made-up value.
	if accountID := strings.TrimSpace(config.ProviderSpecificConfig[CodexAccountIDConfigKey]); accountID != "" {
		httpReq.Header.Set("ChatGPT-Account-Id", accountID)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := sharedHTTPClient.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	if req.Stream {
		headers := make(http.Header)
		headers.Set("Content-Type", "text/event-stream")
		headers.Set("Cache-Control", "no-cache")
		headers.Set("Connection", "keep-alive")
		return &UpstreamResponse{
			Status:  http.StatusOK,
			Headers: headers,
			Body:    translateCodexStream(resp.Body, req.Model),
		}, nil
	}

	aggregated, err := aggregateCodexStream(resp.Body, req.Model)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	return &UpstreamResponse{
		Status:  http.StatusOK,
		Headers: headers,
		Body:    io.NopCloser(bytes.NewReader(aggregated)),
	}, nil
}

// chatToResponsesBody translates the gateway's chat-completions
// request into a Responses API request body. Streaming is forced
// (the backend requires it) and store is false, matching how the
// official CLI calls this endpoint.
func chatToResponsesBody(req *UpstreamRequest) map[string]any {
	instructions, input := chatMessagesToResponsesInput(req.Messages)
	if strings.TrimSpace(instructions) == "" {
		instructions = codexDefaultInstructions
	}
	body := map[string]any{
		"model":        req.Model,
		"instructions": instructions,
		"input":        input,
		"stream":       true,
		"store":        false,
		"include":      []string{"reasoning.encrypted_content"},
	}

	extra := req.Extra
	if tools := chatToolsToResponses(extra["tools"], extra["functions"]); len(tools) > 0 {
		body["tools"] = tools
	}
	if choice, ok := chatToolChoiceToResponses(extra["tool_choice"], extra["function_call"]); ok {
		body["tool_choice"] = choice
	}
	if value, ok := extra["parallel_tool_calls"].(bool); ok {
		body["parallel_tool_calls"] = value
	}
	// Reasoning models (the Codex fleet) reject sampling parameters.
	if !codexReasoningModel(req.Model) {
		for _, key := range []string{"temperature", "top_p"} {
			if value, ok := extra[key]; ok && value != nil {
				body[key] = value
			}
		}
	}
	for _, key := range []string{"max_completion_tokens", "max_output_tokens", "max_tokens"} {
		if value, ok := numericExtra(extra[key]); ok && value > 0 {
			body["max_output_tokens"] = value
			break
		}
	}
	if reasoning, ok := extra["reasoning"].(map[string]any); ok && len(reasoning) > 0 {
		merged := make(map[string]any, len(reasoning)+1)
		for k, v := range reasoning {
			merged[k] = v
		}
		if _, hasSummary := merged["summary"]; !hasSummary {
			merged["summary"] = "auto"
		}
		body["reasoning"] = merged
	} else if effort, ok := extra["reasoning_effort"].(string); ok && effort != "" {
		body["reasoning"] = map[string]any{"effort": effort, "summary": "auto"}
	}
	if format, ok := chatResponseFormatToResponses(extra["response_format"]); ok {
		body["text"] = map[string]any{"format": format}
	}
	for _, key := range []string{"service_tier", "prompt_cache_key"} {
		if value, ok := extra[key]; ok && value != nil {
			body[key] = value
		}
	}
	return body
}

// codexReasoningModel reports whether the model family rejects
// sampling parameters (gpt-5 and later, and the codex variants).
func codexReasoningModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(lower, "codex") {
		return true
	}
	rest, ok := strings.CutPrefix(lower, "gpt-")
	if !ok {
		return false
	}
	digits := ""
	for _, r := range rest {
		if r < '0' || r > '9' {
			break
		}
		digits += string(r)
	}
	if digits == "" {
		return false
	}
	major, err := strconv.Atoi(digits)
	return err == nil && major >= 5
}

func numericExtra(value any) (int, bool) {
	switch v := value.(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		return int(n), err == nil
	}
	return 0, false
}

// chatMessagesToResponsesInput splits chat messages into the
// Responses instructions string (system and developer messages, in
// order) and the input item list (everything else).
func chatMessagesToResponsesInput(messages []map[string]any) (string, []map[string]any) {
	var instructionParts []string
	input := []map[string]any{}
	legacy := &legacyCallIDs{messages: messages}
	for _, message := range messages {
		role, _ := message["role"].(string)
		switch role {
		case "system", "developer":
			if text := chatContentText(message["content"]); text != "" {
				instructionParts = append(instructionParts, text)
			}
		case "assistant":
			input = append(input, chatAssistantToResponsesItems(message, legacy)...)
		case "tool":
			callID, _ := message["tool_call_id"].(string)
			input = append(input, functionCallOutputItem(callID, chatContentText(message["content"])))
		case "function":
			name, _ := message["name"].(string)
			callID := legacy.claim(name)
			if callID == "" {
				callID = name
			}
			input = append(input, functionCallOutputItem(callID, chatContentText(message["content"])))
		default:
			// "user" and anything unrecognised is a user turn.
			input = append(input, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": chatUserContentParts(message["content"]),
			})
		}
	}
	return strings.Join(instructionParts, "\n\n"), input
}

func functionCallOutputItem(callID, output string) map[string]any {
	if output == "" {
		output = "(empty)"
	}
	return map[string]any{
		"type":    "function_call_output",
		"call_id": callID,
		"output":  output,
	}
}

// chatAssistantToResponsesItems emits the assistant text (if any)
// as an output_text message, then one function_call item per
// tool call.
func chatAssistantToResponsesItems(message map[string]any, legacy *legacyCallIDs) []map[string]any {
	var items []map[string]any
	if text := chatContentText(message["content"]); text != "" {
		items = append(items, map[string]any{
			"type": "message",
			"role": "assistant",
			"content": []map[string]any{
				{"type": "output_text", "text": text},
			},
		})
	}
	for _, raw := range anyList(message["tool_calls"]) {
		call, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := call["function"].(map[string]any)
		items = append(items, functionCallItem(
			stringField(call, "id"),
			stringField(fn, "name"),
			stringField(fn, "arguments"),
		))
	}
	// Legacy single function_call (pre-tool_calls shape).
	if fn, ok := message["function_call"].(map[string]any); ok && len(anyList(message["tool_calls"])) == 0 {
		name := stringField(fn, "name")
		items = append(items, functionCallItem(legacy.assign(name), name, stringField(fn, "arguments")))
	}
	return items
}

func functionCallItem(callID, name, arguments string) map[string]any {
	if arguments == "" {
		arguments = "{}"
	}
	return map[string]any{
		"type":      "function_call",
		"call_id":   callID,
		"name":      name,
		"arguments": arguments,
	}
}

// legacyCallIDs pairs legacy function_call / role=function turns,
// which carry no call ids, by name in message order. Generated ids
// skip ids already used by real tool_calls in the same history.
type legacyCallIDs struct {
	messages []map[string]any
	used     map[string]bool
	next     int
	pending  map[string][]string
}

func (l *legacyCallIDs) init() {
	if l.used != nil {
		return
	}
	l.used = map[string]bool{}
	l.pending = map[string][]string{}
	for _, message := range l.messages {
		for _, raw := range anyList(message["tool_calls"]) {
			if call, ok := raw.(map[string]any); ok {
				if id := stringField(call, "id"); id != "" {
					l.used[id] = true
				}
			}
		}
		if id := stringField(message, "tool_call_id"); id != "" {
			l.used[id] = true
		}
	}
}

func (l *legacyCallIDs) assign(name string) string {
	l.init()
	for {
		l.next++
		id := fmt.Sprintf("call_legacy_%d", l.next)
		if !l.used[id] {
			l.used[id] = true
			l.pending[name] = append(l.pending[name], id)
			return id
		}
	}
}

func (l *legacyCallIDs) claim(name string) string {
	l.init()
	queue := l.pending[name]
	if len(queue) == 0 {
		return ""
	}
	l.pending[name] = queue[1:]
	return queue[0]
}

// chatUserContentParts converts chat user content (string or part
// array) into Responses input parts. Text and image_url parts are
// translated; other part types are dropped (see the file header).
func chatUserContentParts(content any) []map[string]any {
	switch value := content.(type) {
	case string:
		return []map[string]any{{"type": "input_text", "text": value}}
	case []any:
		parts := []map[string]any{}
		for _, raw := range value {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			switch stringField(part, "type") {
			case "text", "input_text":
				parts = append(parts, map[string]any{"type": "input_text", "text": stringField(part, "text")})
			case "image_url":
				image, _ := part["image_url"].(map[string]any)
				converted := map[string]any{"type": "input_image", "image_url": stringField(image, "url")}
				if detail := stringField(image, "detail"); detail != "" {
					converted["detail"] = detail
				}
				parts = append(parts, converted)
			case "input_image":
				parts = append(parts, part)
			}
		}
		if len(parts) == 0 {
			return []map[string]any{{"type": "input_text", "text": ""}}
		}
		return parts
	case []map[string]any:
		list := make([]any, 0, len(value))
		for _, item := range value {
			list = append(list, item)
		}
		return chatUserContentParts(list)
	default:
		return []map[string]any{{"type": "input_text", "text": chatContentText(content)}}
	}
}

// chatContentText flattens chat content (string or text-part array)
// to plain text.
func chatContentText(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		var builder strings.Builder
		for _, raw := range value {
			if part, ok := raw.(map[string]any); ok {
				builder.WriteString(stringField(part, "text"))
			}
		}
		return builder.String()
	case []map[string]any:
		var builder strings.Builder
		for _, part := range value {
			builder.WriteString(stringField(part, "text"))
		}
		return builder.String()
	}
	return ""
}

// chatToolsToResponses flattens chat tool definitions
// ({type:function, function:{...}}) into the Responses shape
// ({type:function, name, ...}). Definitions already in Responses
// shape pass through; legacy functions[] become function tools.
func chatToolsToResponses(toolsRaw, functionsRaw any) []map[string]any {
	var out []map[string]any
	for _, raw := range anyList(toolsRaw) {
		tool, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		toolType := strings.ToLower(strings.TrimSpace(stringField(tool, "type")))
		if strings.HasPrefix(toolType, "web_search") {
			out = append(out, map[string]any{"type": "web_search"})
			continue
		}
		fn, hasFunction := tool["function"].(map[string]any)
		if !hasFunction {
			// Already Responses-shaped (or a hosted tool): keep as-is.
			out = append(out, tool)
			continue
		}
		out = append(out, responsesFunctionTool(fn))
	}
	for _, raw := range anyList(functionsRaw) {
		if fn, ok := raw.(map[string]any); ok {
			out = append(out, responsesFunctionTool(fn))
		}
	}
	return out
}

func responsesFunctionTool(fn map[string]any) map[string]any {
	tool := map[string]any{
		"type": "function",
		"name": stringField(fn, "name"),
	}
	if description := stringField(fn, "description"); description != "" {
		tool["description"] = description
	}
	if parameters, ok := fn["parameters"]; ok && parameters != nil {
		tool["parameters"] = parameters
	} else {
		tool["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if strict, ok := fn["strict"].(bool); ok {
		tool["strict"] = strict
	} else {
		tool["strict"] = false
	}
	return tool
}

// chatToolChoiceToResponses maps chat tool_choice (and legacy
// function_call) onto the Responses shape.
func chatToolChoiceToResponses(choiceRaw, functionCallRaw any) (any, bool) {
	switch choice := choiceRaw.(type) {
	case string:
		if choice == "" {
			return nil, false
		}
		return choice, true
	case map[string]any:
		if fn, ok := choice["function"].(map[string]any); ok {
			if name := stringField(fn, "name"); name != "" {
				return map[string]any{"type": "function", "name": name}, true
			}
		}
		return choice, true
	}
	switch legacy := functionCallRaw.(type) {
	case string:
		if legacy == "none" || legacy == "auto" {
			return legacy, true
		}
	case map[string]any:
		if name := stringField(legacy, "name"); name != "" {
			return map[string]any{"type": "function", "name": name}, true
		}
	}
	return nil, false
}

// chatResponseFormatToResponses maps chat response_format onto
// Responses text.format.
func chatResponseFormatToResponses(raw any) (map[string]any, bool) {
	format, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	switch stringField(format, "type") {
	case "text":
		return map[string]any{"type": "text"}, true
	case "json_object":
		return map[string]any{"type": "json_object"}, true
	case "json_schema":
		schema, _ := format["json_schema"].(map[string]any)
		converted := map[string]any{"type": "json_schema"}
		for _, key := range []string{"name", "schema", "strict", "description"} {
			if value, ok := schema[key]; ok {
				converted[key] = value
			}
		}
		return converted, true
	}
	return nil, false
}

func anyList(value any) []any {
	switch list := value.(type) {
	case []any:
		return list
	case []map[string]any:
		out := make([]any, 0, len(list))
		for _, item := range list {
			out = append(out, item)
		}
		return out
	}
	return nil
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	value, _ := m[key].(string)
	return value
}

// codexToolCall accumulates one function call across stream events.
type codexToolCall struct {
	id        string
	name      string
	arguments strings.Builder
	argsSeen  bool
}

// codexStreamState folds Responses stream events into chat-shaped
// state shared by the streaming translator and the non-streaming
// aggregator.
type codexStreamState struct {
	id            string
	model         string
	text          strings.Builder
	textDeltaSeen bool
	toolCalls     []*codexToolCall
	toolByOutput  map[int]int
	inputTokens   int
	outputTokens  int
	usageSeen     bool
	finishReason  string
	errorMessage  string
}

func newCodexStreamState(model string) *codexStreamState {
	return &codexStreamState{
		id:           fmt.Sprintf("codex-%d", time.Now().UnixNano()),
		model:        model,
		toolByOutput: map[int]int{},
	}
}

// apply folds one Responses event into the state and returns the
// chat delta payloads a streaming caller should emit for it.
func (s *codexStreamState) apply(event map[string]any) []map[string]any {
	switch stringField(event, "type") {
	case "response.created", "response.in_progress":
		if response, ok := event["response"].(map[string]any); ok {
			if id := stringField(response, "id"); id != "" {
				s.id = id
			}
			if model := stringField(response, "model"); model != "" {
				s.model = model
			}
		}
	case "response.output_text.delta":
		delta := stringField(event, "delta")
		if delta == "" {
			return nil
		}
		s.textDeltaSeen = true
		s.text.WriteString(delta)
		return []map[string]any{{"content": delta}}
	case "response.output_text.done":
		// Some upstreams send only the final text; emit it when no
		// deltas arrived so the caller still sees the content.
		if s.textDeltaSeen {
			return nil
		}
		text := stringField(event, "text")
		if text == "" {
			return nil
		}
		s.textDeltaSeen = true
		s.text.WriteString(text)
		return []map[string]any{{"content": text}}
	case "response.reasoning_summary_text.delta":
		if delta := stringField(event, "delta"); delta != "" {
			return []map[string]any{{"reasoning_content": delta}}
		}
	case "response.output_item.added":
		item, _ := event["item"].(map[string]any)
		if stringField(item, "type") != "function_call" {
			return nil
		}
		idx, call := s.toolCallFor(outputIndex(event), item)
		return []map[string]any{toolCallDelta(idx, call.id, call.name, "")}
	case "response.function_call_arguments.delta":
		delta := stringField(event, "delta")
		if delta == "" {
			return nil
		}
		idx, call := s.toolCallFor(outputIndex(event), nil)
		call.argsSeen = true
		call.arguments.WriteString(delta)
		return []map[string]any{{
			"tool_calls": []map[string]any{
				{"index": idx, "function": map[string]any{"arguments": delta}},
			},
		}}
	case "response.function_call_arguments.done":
		_, call := s.toolCallFor(outputIndex(event), nil)
		if call.argsSeen {
			return nil
		}
		arguments := stringField(event, "arguments")
		call.argsSeen = true
		call.arguments.WriteString(arguments)
		idx := s.toolByOutput[outputIndex(event)]
		return []map[string]any{{
			"tool_calls": []map[string]any{
				{"index": idx, "function": map[string]any{"arguments": arguments}},
			},
		}}
	case "response.output_item.done":
		item, _ := event["item"].(map[string]any)
		switch stringField(item, "type") {
		case "function_call":
			_, call := s.toolCallFor(outputIndex(event), item)
			if !call.argsSeen {
				if arguments := stringField(item, "arguments"); arguments != "" {
					call.argsSeen = true
					call.arguments.WriteString(arguments)
					idx := s.toolByOutput[outputIndex(event)]
					return []map[string]any{{
						"tool_calls": []map[string]any{
							{"index": idx, "function": map[string]any{"arguments": arguments}},
						},
					}}
				}
			}
		case "message":
			if s.textDeltaSeen {
				return nil
			}
			if text := responsesMessageText(item); text != "" {
				s.textDeltaSeen = true
				s.text.WriteString(text)
				return []map[string]any{{"content": text}}
			}
		}
	case "response.completed", "response.incomplete":
		response, _ := event["response"].(map[string]any)
		return s.applyFinalResponse(response)
	case "response.failed":
		response, _ := event["response"].(map[string]any)
		if errObj, ok := response["error"].(map[string]any); ok {
			s.errorMessage = stringField(errObj, "message")
		}
		if s.errorMessage == "" {
			s.errorMessage = "codex upstream response failed"
		}
	case "error":
		if message := stringField(event, "message"); message != "" {
			s.errorMessage = message
		} else if errObj, ok := event["error"].(map[string]any); ok {
			s.errorMessage = stringField(errObj, "message")
		}
		if s.errorMessage == "" {
			s.errorMessage = "codex upstream stream error"
		}
	}
	return nil
}

// applyFinalResponse records usage/finish state from the terminal
// response object and backfills any content that never arrived as
// deltas.
func (s *codexStreamState) applyFinalResponse(response map[string]any) []map[string]any {
	if response == nil {
		return nil
	}
	if id := stringField(response, "id"); id != "" {
		s.id = id
	}
	if model := stringField(response, "model"); model != "" {
		s.model = model
	}
	if usage, ok := response["usage"].(map[string]any); ok {
		if value, ok := numericExtra(usage["input_tokens"]); ok {
			s.inputTokens = value
			s.usageSeen = true
		}
		if value, ok := numericExtra(usage["output_tokens"]); ok {
			s.outputTokens = value
			s.usageSeen = true
		}
	}
	if details, ok := response["incomplete_details"].(map[string]any); ok {
		if stringField(details, "reason") == "max_output_tokens" {
			s.finishReason = "length"
		}
	}

	var deltas []map[string]any
	for _, raw := range anyList(response["output"]) {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch stringField(item, "type") {
		case "message":
			if !s.textDeltaSeen {
				if text := responsesMessageText(item); text != "" {
					s.textDeltaSeen = true
					s.text.WriteString(text)
					deltas = append(deltas, map[string]any{"content": text})
				}
			}
		case "function_call":
			if s.findToolCall(stringField(item, "call_id")) == nil {
				call := &codexToolCall{id: stringField(item, "call_id"), name: stringField(item, "name"), argsSeen: true}
				call.arguments.WriteString(stringField(item, "arguments"))
				s.toolCalls = append(s.toolCalls, call)
				deltas = append(deltas, toolCallDelta(len(s.toolCalls)-1, call.id, call.name, call.arguments.String()))
			}
		}
	}
	return deltas
}

func (s *codexStreamState) findToolCall(callID string) *codexToolCall {
	if callID == "" {
		return nil
	}
	for _, call := range s.toolCalls {
		if call.id == callID {
			return call
		}
	}
	return nil
}

// toolCallFor returns the chat tool-call index and accumulator for
// one Responses output_index, creating it (from the item, when
// present) on first sight.
func (s *codexStreamState) toolCallFor(outputIdx int, item map[string]any) (int, *codexToolCall) {
	if idx, ok := s.toolByOutput[outputIdx]; ok {
		call := s.toolCalls[idx]
		if item != nil {
			if call.id == "" {
				call.id = stringField(item, "call_id")
			}
			if call.name == "" {
				call.name = stringField(item, "name")
			}
		}
		return idx, call
	}
	call := &codexToolCall{}
	if item != nil {
		call.id = stringField(item, "call_id")
		call.name = stringField(item, "name")
	}
	if call.id == "" {
		call.id = fmt.Sprintf("call_%d", time.Now().UnixNano())
	}
	s.toolCalls = append(s.toolCalls, call)
	idx := len(s.toolCalls) - 1
	s.toolByOutput[outputIdx] = idx
	return idx, call
}

func (s *codexStreamState) resolvedFinishReason() string {
	if s.finishReason != "" {
		return s.finishReason
	}
	if len(s.toolCalls) > 0 {
		return "tool_calls"
	}
	return "stop"
}

// usage builds the chat usage payload, estimating output tokens
// locally when the upstream never reported usage (same policy as
// the Anthropic stream translator, so metering never reads zero
// for a non-empty reply).
func (s *codexStreamState) usage() map[string]any {
	output := s.outputTokens
	estimated := false
	if output == 0 && s.text.Len() > 0 {
		output = protocol.EstimateTokens(s.text.String())
		estimated = true
	}
	if !s.usageSeen && (output > 0 || s.inputTokens > 0) {
		estimated = true
	}
	return protocol.ChatUsage(s.inputTokens, output, estimated)
}

func toolCallDelta(index int, id, name, arguments string) map[string]any {
	return map[string]any{
		"tool_calls": []map[string]any{
			{
				"index": index,
				"id":    id,
				"type":  "function",
				"function": map[string]any{
					"name":      name,
					"arguments": arguments,
				},
			},
		},
	}
}

func outputIndex(event map[string]any) int {
	if value, ok := numericExtra(event["output_index"]); ok {
		return value
	}
	return 0
}

// responsesMessageText extracts output_text content from a
// Responses message item.
func responsesMessageText(item map[string]any) string {
	var builder strings.Builder
	for _, raw := range anyList(item["content"]) {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if stringField(part, "type") == "output_text" || stringField(part, "type") == "text" {
			builder.WriteString(stringField(part, "text"))
		}
	}
	return builder.String()
}

// scanCodexEvents reads Responses SSE events and hands each decoded
// event to fn. A body that is a single JSON response object (some
// proxies answer non-streaming despite stream=true) is delivered
// as one synthetic response.completed event.
func scanCodexEvents(body io.Reader, fn func(event map[string]any) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var dataLines []string
	sawEvent := false
	var rawFallback strings.Builder

	flush := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = nil
		if data == "[DONE]" {
			return nil
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return nil
		}
		sawEvent = true
		return fn(event)
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimSpace(value))
			continue
		}
		if strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		rawFallback.WriteString(line)
		rawFallback.WriteString("\n")
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	if !sawEvent && strings.TrimSpace(rawFallback.String()) != "" {
		var response map[string]any
		if err := json.Unmarshal([]byte(rawFallback.String()), &response); err == nil {
			if _, hasOutput := response["output"]; hasOutput {
				return fn(map[string]any{"type": "response.completed", "response": response})
			}
			if errObj, ok := response["error"].(map[string]any); ok {
				return fn(map[string]any{"type": "error", "error": errObj})
			}
		}
	}
	return nil
}

// translateCodexStream converts the Responses SSE stream into an
// OpenAI chat.completion.chunk SSE stream.
func translateCodexStream(body io.ReadCloser, model string) io.ReadCloser {
	reader, writer := io.Pipe()
	go func() {
		defer body.Close()
		defer writer.Close()

		state := newCodexStreamState(model)
		created := time.Now().Unix()
		sentRole := false
		finished := false

		chunk := func(delta map[string]any, finishReason any) error {
			choice := map[string]any{"index": 0, "delta": delta}
			if finishReason != nil {
				choice["finish_reason"] = finishReason
			}
			return writeSSEChunk(writer, map[string]any{
				"id":      state.id,
				"object":  "chat.completion.chunk",
				"created": created,
				"model":   state.model,
				"choices": []map[string]any{choice},
			})
		}
		ensureRole := func() error {
			if sentRole {
				return nil
			}
			sentRole = true
			return chunk(map[string]any{"role": "assistant"}, nil)
		}
		finish := func() error {
			if finished {
				return nil
			}
			finished = true
			if err := ensureRole(); err != nil {
				return err
			}
			if state.errorMessage != "" {
				payload, _ := json.Marshal(map[string]any{
					"error": map[string]any{
						"message": state.errorMessage,
						"type":    "upstream_error",
					},
				})
				if _, err := fmt.Fprintf(writer, "data: %s\n\n", payload); err != nil {
					return err
				}
			}
			if err := chunk(map[string]any{"usage": state.usage()}, state.resolvedFinishReason()); err != nil {
				return err
			}
			_, err := io.WriteString(writer, "data: [DONE]\n\n")
			return err
		}

		err := scanCodexEvents(body, func(event map[string]any) error {
			for _, delta := range state.apply(event) {
				if err := ensureRole(); err != nil {
					return err
				}
				if err := chunk(delta, nil); err != nil {
					return err
				}
			}
			if stringField(event, "type") == "response.completed" ||
				stringField(event, "type") == "response.incomplete" ||
				stringField(event, "type") == "response.failed" {
				return finish()
			}
			return nil
		})
		if err != nil {
			_ = writer.CloseWithError(err)
			return
		}
		if err := finish(); err != nil {
			_ = writer.CloseWithError(err)
		}
	}()
	return reader
}

// aggregateCodexStream folds the forced-stream Responses reply into
// one chat.completion JSON document for non-streaming callers.
func aggregateCodexStream(body io.Reader, model string) ([]byte, error) {
	state := newCodexStreamState(model)
	if err := scanCodexEvents(body, func(event map[string]any) error {
		state.apply(event)
		return nil
	}); err != nil {
		return nil, classifyError(err)
	}
	if state.errorMessage != "" {
		return nil, &ProviderError{
			Type:       "upstream_error",
			Message:    state.errorMessage,
			StatusCode: http.StatusBadGateway,
			Retryable:  true,
		}
	}

	message := map[string]any{
		"role":    "assistant",
		"content": state.text.String(),
	}
	if len(state.toolCalls) > 0 {
		toolCalls := make([]map[string]any, 0, len(state.toolCalls))
		for _, call := range state.toolCalls {
			arguments := call.arguments.String()
			if arguments == "" {
				arguments = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"id":   call.id,
				"type": "function",
				"function": map[string]any{
					"name":      call.name,
					"arguments": arguments,
				},
			})
		}
		message["tool_calls"] = toolCalls
	}

	return json.Marshal(map[string]any{
		"id":      state.id,
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   state.model,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       message,
				"finish_reason": state.resolvedFinishReason(),
			},
		},
		"usage": state.usage(),
	})
}
