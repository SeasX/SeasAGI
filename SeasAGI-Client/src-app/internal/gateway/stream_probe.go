package gateway

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// Limits on what the probe may hold back before committing. A stream that sends only startup
// placeholders past these limits is committed as-is rather than buffered without bound.
const (
	streamProbeReadSize         = 32 * 1024
	streamProbeMaxStartupBytes  = 1 << 20
	streamProbeMaxStartupEvents = 512
	streamProbeErrorDetailLimit = 256
)

// errStreamEndedBeforeContent marks a stream that closed (or failed to read) before producing any
// valid output event.
var errStreamEndedBeforeContent = errors.New("stream ended before first content")

// streamEventError is an error the upstream delivered inside a 200 stream (an OpenAI `error` chunk,
// an Anthropic `error` event, or a Responses `error` / `response.failed` / `response.incomplete` /
// `response.cancelled` event) before the first valid output.
type streamEventError struct {
	Detail string
}

func (e *streamEventError) Error() string {
	if e.Detail == "" {
		return "upstream stream error before first content"
	}
	return "upstream stream error before first content: " + e.Detail
}

// sseVerdict is how a single SSE event affects the commit decision.
type sseVerdict int

const (
	// sseStartup: an empty placeholder (role-only delta, message_start, ping, response.created...);
	// held back until real output arrives.
	sseStartup sseVerdict = iota
	// sseOutput: real output (text, reasoning, tool call, finish reason, unknown shape): commit.
	sseOutput
	// sseCompleted: a clean protocol-level completion (message_stop, response.completed): commit.
	sseCompleted
	// sseEmptyDone: an OpenAI `[DONE]` before any output or finish reason: a truncated stream.
	sseEmptyDone
	// sseError: an error event inside the stream.
	sseError
)

// peekStreamStart probes an upstream SSE body before anything is written to the client.
//
// It reads whole SSE events and, per protocol (OpenAI Chat, OpenAI Responses, Anthropic Messages,
// detected from each event's shape), holds back startup placeholders such as a role-only delta,
// Anthropic message_start/ping/empty content_block_start, or Responses response.created/in_progress.
// The stream is committed at the first valid output (text, reasoning, tool call, finish reason) or
// clean completion, and every held-back byte is replayed in the original order, unchanged.
//
// If the stream ends, fails to read, or delivers an error event before that point, the body is
// closed and an error is returned so the gateway can discard the buffer and fail over to the next
// candidate. Bodies that are not SSE at all are committed untouched (previous behavior).
func peekStreamStart(body io.ReadCloser) (io.ReadCloser, error) {
	if body == nil {
		return nil, errStreamEndedBeforeContent
	}
	reader := bufio.NewReaderSize(body, streamProbeReadSize)
	var held bytes.Buffer
	var event sseEventLines
	sawField := false
	events := 0

	commit := func() io.ReadCloser {
		return &replayReadCloser{
			prefix: held.Bytes(),
			rest:   &readerWithCloser{Reader: reader, Closer: body},
		}
	}
	fail := func(err error) (io.ReadCloser, error) {
		_ = body.Close()
		return nil, err
	}
	decide := func() (done bool, rc io.ReadCloser, err error) {
		verdict, detail := event.inspect()
		event.reset()
		events++
		switch verdict {
		case sseOutput, sseCompleted:
			return true, commit(), nil
		case sseError:
			_, err := fail(&streamEventError{Detail: detail})
			return true, nil, err
		case sseEmptyDone:
			_, err := fail(errStreamEndedBeforeContent)
			return true, nil, err
		}
		return false, nil, nil
	}

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimRight(line, "\r\n")
			if !sawField && len(trimmed) > 0 {
				if !isSSEFieldLine(trimmed) {
					// Not an event stream (e.g. a provider that ignored stream=true): pass through untouched.
					held.Write(line)
					return commit(), nil
				}
				sawField = true
			}
			held.Write(line)
			if len(trimmed) == 0 {
				if done, rc, err := decide(); done {
					return rc, err
				}
			} else {
				event.add(trimmed)
			}
			if held.Len() > streamProbeMaxStartupBytes || events > streamProbeMaxStartupEvents {
				return commit(), nil
			}
		}
		if readErr != nil {
			if readErr == io.EOF && event.hasData() {
				// Final event without a trailing blank line.
				if done, rc, err := decide(); done {
					return rc, err
				}
			}
			if readErr == io.EOF {
				return fail(errStreamEndedBeforeContent)
			}
			return fail(fmt.Errorf("%w: %v", errStreamEndedBeforeContent, readErr))
		}
	}
}

// isSSEFieldLine reports whether a non-empty line is an SSE field or comment.
func isSSEFieldLine(line []byte) bool {
	if line[0] == ':' {
		return true
	}
	for _, field := range []string{"data", "event", "id", "retry"} {
		if bytes.HasPrefix(line, []byte(field)) {
			rest := line[len(field):]
			if len(rest) == 0 || rest[0] == ':' {
				return true
			}
		}
	}
	return false
}

// sseEventLines accumulates the fields of one SSE event.
type sseEventLines struct {
	name string
	data []string
}

func (e *sseEventLines) add(line []byte) {
	if line[0] == ':' {
		return
	}
	field, value, _ := strings.Cut(string(line), ":")
	value = strings.TrimPrefix(value, " ")
	switch field {
	case "event":
		e.name = strings.TrimSpace(value)
	case "data":
		e.data = append(e.data, value)
	}
}

func (e *sseEventLines) hasData() bool { return len(e.data) > 0 }

func (e *sseEventLines) reset() {
	e.name = ""
	e.data = nil
}

func (e *sseEventLines) inspect() (sseVerdict, string) {
	if !e.hasData() {
		// Comment / keep-alive / event without data: never output on its own.
		if e.name == "error" {
			return sseError, "error event"
		}
		return sseStartup, ""
	}
	return inspectSSEEvent(e.name, strings.Join(e.data, "\n"))
}

var anthropicStreamEventTypes = map[string]bool{
	"message_start":       true,
	"message_delta":       true,
	"message_stop":        true,
	"content_block_start": true,
	"content_block_delta": true,
	"content_block_stop":  true,
	"ping":                true,
}

// inspectSSEEvent classifies one SSE event by its name and data. The protocol is detected from the
// event shape so the same probe covers OpenAI Chat chunks (choices), Responses events
// (type "response.*") and Anthropic Messages events.
func inspectSSEEvent(name, data string) (sseVerdict, string) {
	data = strings.TrimSpace(data)
	if data == "" {
		return sseStartup, ""
	}
	if data == "[DONE]" {
		return sseEmptyDone, ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(data), &obj); err != nil || obj == nil {
		if name == "error" {
			return sseError, truncateDetail(data)
		}
		// Unknown payload: do not hold the stream hostage on a shape we cannot read.
		return sseOutput, ""
	}

	typ, _ := obj["type"].(string)
	if name == "error" || typ == "error" || (nonEmptyValue(obj["error"]) && !strings.HasPrefix(typ, "response.")) {
		return sseError, streamErrorDetail(obj)
	}
	switch {
	case strings.HasPrefix(typ, "response."):
		return inspectResponsesEvent(typ, obj)
	case anthropicStreamEventTypes[typ]:
		return inspectAnthropicEvent(typ, obj)
	}
	if _, ok := obj["choices"]; ok {
		return inspectChatChunk(obj)
	}
	return sseOutput, ""
}

// inspectChatChunk classifies an OpenAI Chat Completions chunk.
func inspectChatChunk(obj map[string]any) (sseVerdict, string) {
	choices, ok := obj["choices"].([]any)
	if !ok {
		return sseOutput, ""
	}
	if nonEmptyValue(obj["citations"]) {
		return sseOutput, ""
	}
	for _, raw := range choices {
		choice, ok := raw.(map[string]any)
		if !ok {
			return sseOutput, ""
		}
		if reason, _ := choice["finish_reason"].(string); reason != "" {
			if reason == "error" {
				return sseError, "finish_reason=error"
			}
			return sseOutput, ""
		}
		if nonEmptyValue(choice["message"]) {
			return sseOutput, ""
		}
		if logprobs, ok := choice["logprobs"].(map[string]any); ok &&
			(nonEmptyValue(logprobs["content"]) || nonEmptyValue(logprobs["refusal"])) {
			return sseOutput, ""
		}
		delta, _ := choice["delta"].(map[string]any)
		for key, value := range delta {
			if key == "role" {
				continue
			}
			if nonEmptyValue(value) {
				return sseOutput, ""
			}
		}
	}
	// Role-only / empty deltas and usage-only chunks (choices: []) are startup placeholders.
	return sseStartup, ""
}

// inspectResponsesEvent classifies an OpenAI Responses API stream event.
func inspectResponsesEvent(typ string, obj map[string]any) (sseVerdict, string) {
	response, _ := obj["response"].(map[string]any)
	switch typ {
	case "response.failed":
		return sseError, responsesFailureDetail(response, "response failed")
	case "response.incomplete":
		detail := "response incomplete"
		if incomplete, ok := response["incomplete_details"].(map[string]any); ok {
			if reason, _ := incomplete["reason"].(string); reason != "" {
				detail += ": " + reason
			}
		}
		return sseError, detail
	case "response.cancelled":
		return sseError, "response cancelled"
	case "response.completed":
		status, _ := response["status"].(string)
		if status == "" || status == "completed" {
			return sseCompleted, ""
		}
		return sseError, responsesFailureDetail(response, "response "+status)
	case "response.created", "response.in_progress", "response.queued":
		if nonEmptyValue(response["output"]) {
			return sseOutput, ""
		}
		return sseStartup, ""
	case "response.output_item.added":
		item, _ := obj["item"].(map[string]any)
		itemType, _ := item["type"].(string)
		// Tool calls are output from item.added on; only empty message/reasoning shells are placeholders.
		if (itemType == "message" || itemType == "reasoning") &&
			!nonEmptyValue(item["content"]) && !nonEmptyValue(item["summary"]) &&
			!nonEmptyValue(item["encrypted_content"]) {
			return sseStartup, ""
		}
		return sseOutput, ""
	case "response.content_part.added", "response.reasoning_summary_part.added":
		part, _ := obj["part"].(map[string]any)
		if part != nil && !nonEmptyValue(part["text"]) && !nonEmptyValue(part["refusal"]) {
			return sseStartup, ""
		}
		return sseOutput, ""
	}
	if strings.HasSuffix(typ, ".delta") {
		if nonEmptyValue(obj["delta"]) {
			return sseOutput, ""
		}
		return sseStartup, ""
	}
	return sseOutput, ""
}

// inspectAnthropicEvent classifies an Anthropic Messages stream event.
func inspectAnthropicEvent(typ string, obj map[string]any) (sseVerdict, string) {
	switch typ {
	case "message_start":
		message, _ := obj["message"].(map[string]any)
		if nonEmptyValue(message["content"]) {
			return sseOutput, ""
		}
		return sseStartup, ""
	case "ping", "content_block_stop":
		return sseStartup, ""
	case "content_block_start":
		block, _ := obj["content_block"].(map[string]any)
		blockType, _ := block["type"].(string)
		// Tool use and other blocks commit immediately; only empty text/thinking blocks are placeholders.
		if (blockType == "text" || blockType == "thinking") &&
			!nonEmptyValue(block["text"]) && !nonEmptyValue(block["thinking"]) &&
			!nonEmptyValue(block["signature"]) && !nonEmptyValue(block["citations"]) {
			return sseStartup, ""
		}
		return sseOutput, ""
	case "content_block_delta":
		delta, _ := obj["delta"].(map[string]any)
		for key, value := range delta {
			if key == "type" {
				continue
			}
			if nonEmptyValue(value) {
				return sseOutput, ""
			}
		}
		return sseStartup, ""
	case "message_delta":
		delta, _ := obj["delta"].(map[string]any)
		if reason, _ := delta["stop_reason"].(string); reason != "" {
			return sseOutput, ""
		}
		return sseStartup, ""
	case "message_stop":
		return sseCompleted, ""
	}
	return sseOutput, ""
}

// streamErrorDetail extracts a short, human-readable message from an error event payload.
func streamErrorDetail(obj map[string]any) string {
	parts := make([]string, 0, 3)
	switch e := obj["error"].(type) {
	case string:
		parts = append(parts, e)
	case map[string]any:
		for _, key := range []string{"type", "code", "message"} {
			if v, ok := e[key].(string); ok && v != "" {
				parts = append(parts, v)
			}
		}
	}
	if len(parts) == 0 {
		for _, key := range []string{"code", "message"} {
			if v, ok := obj[key].(string); ok && v != "" {
				parts = append(parts, v)
			}
		}
	}
	if len(parts) == 0 {
		return "error event"
	}
	return truncateDetail(strings.Join(parts, ": "))
}

func responsesFailureDetail(response map[string]any, fallback string) string {
	if e, ok := response["error"].(map[string]any); ok {
		if detail := streamErrorDetail(map[string]any{"error": e}); detail != "error event" {
			return detail
		}
	}
	return fallback
}

func truncateDetail(s string) string {
	if len(s) > streamProbeErrorDetailLimit {
		return s[:streamProbeErrorDetailLimit] + "..."
	}
	return s
}

// nonEmptyValue reports whether a decoded JSON value carries something: not null, "", [] or {}.
func nonEmptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

// preContentStreamError builds the provider error used when a stream fails before any content.
// Status 502 keeps it on the retryable path in ErrorClassifier and counts toward the circuit
// breaker, matching how a 5xx from the upstream is treated.
func preContentStreamError(cause error) error {
	message := "upstream stream ended before first content"
	var eventErr *streamEventError
	if errors.As(cause, &eventErr) {
		message = eventErr.Error()
	}
	return &providers.ProviderError{
		Type:       "upstream_stream_error",
		Message:    message,
		StatusCode: 502,
		Retryable:  true,
	}
}

// readerWithCloser reads from the buffered reader but closes the underlying body.
type readerWithCloser struct {
	io.Reader
	io.Closer
}

// replayReadCloser replays the probed prefix and then continues reading the original body.
type replayReadCloser struct {
	prefix []byte
	rest   io.ReadCloser
}

func (r *replayReadCloser) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		return n, nil
	}
	return r.rest.Read(p)
}

func (r *replayReadCloser) Close() error {
	if r.rest != nil {
		return r.rest.Close()
	}
	return nil
}
