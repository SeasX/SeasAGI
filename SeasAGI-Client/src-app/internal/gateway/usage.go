package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// maxCapturedBody limits the number of response body bytes captured in the bypass path to avoid large responses (images/audio) using too much memory.
const maxCapturedBody = 4 << 20

// usageCapture captures usage info in a bypass path of the response write path: HTTP status code, TTFT, token usage, and rate limit snapshot.
// It implements http.ResponseWriter (and passes through Flush) without changing the original response semantics.
type usageCapture struct {
	http.ResponseWriter

	mu       sync.Mutex
	start    time.Time
	status   int
	ttftMs   int64 // -1 means the first byte has not been received yet
	stream   bool
	raw      bytes.Buffer
	lineBuf  []byte
	sseUsage map[string]any

	// Stream tool-call hold: tool-call deltas are buffered until the guardrail verdict
	// returns, so a violating tool call is never delivered to the caller.
	streamGuard   func(args string) bool
	streamBlocked bool
	held          []byte
	heldArgs      strings.Builder
	heldActive    bool

	// responseID records the Responses response id, used for local continuation binding (P1-5).
	responseID string

	// trace receives first-byte commit and streaming progress for the live log page (may be nil).
	trace *livetrace.Request
}

func newUsageCapture(w http.ResponseWriter, stream bool) *usageCapture {
	return &usageCapture{ResponseWriter: w, start: time.Now(), ttftMs: -1, stream: stream}
}

// setStreamGuard installs the tool-call guardrail used to hold streamed tool calls.
func (c *usageCapture) setStreamGuard(fn func(args string) bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.streamGuard = fn
	c.mu.Unlock()
}

func (c *usageCapture) WriteHeader(status int) {
	c.mu.Lock()
	c.status = status
	c.mu.Unlock()
	c.ResponseWriter.WriteHeader(status)
}

// setTrace attaches the live trace that observes this response.
func (c *usageCapture) setTrace(trace *livetrace.Request) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.trace = trace
	c.mu.Unlock()
}

// observeWrite reports commit/progress to the live trace; it must be called without c.mu held so
// the hub lock is never nested inside the capture lock. Error responses never count as committed.
func (c *usageCapture) observeWrite(trace *livetrace.Request, first bool, status int, ttftMs int64) {
	if trace == nil || status >= http.StatusBadRequest {
		return
	}
	if first {
		trace.Commit(ttftMs)
	}
	if c.stream {
		trace.AddOutput()
	}
}

func (c *usageCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	first := c.ttftMs < 0
	if first {
		c.ttftMs = time.Since(c.start).Milliseconds()
	}
	trace, status, ttftMs := c.trace, c.status, c.ttftMs
	if !c.stream {
		if c.raw.Len() < maxCapturedBody {
			remaining := maxCapturedBody - c.raw.Len()
			if remaining > len(p) {
				remaining = len(p)
			}
			c.raw.Write(p[:remaining])
		}
		c.mu.Unlock()
		c.observeWrite(trace, first, status, ttftMs)
		return c.ResponseWriter.Write(p)
	}
	out := c.processStreamLocked(p)
	c.mu.Unlock()
	c.observeWrite(trace, first, status, ttftMs)
	if len(out) == 0 {
		return len(p), nil
	}
	if _, err := c.ResponseWriter.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush passes through the underlying http.Flusher to keep streaming responses outputting in real time.
func (c *usageCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// processStreamLocked parses SSE lines, extracts usage, and holds tool-call deltas until the verdict.
// It returns the bytes that may be forwarded; the caller must hold c.mu.
func (c *usageCapture) processStreamLocked(p []byte) []byte {
	c.lineBuf = append(c.lineBuf, p...)
	out := make([]byte, 0, len(p))
	for {
		idx := bytes.IndexByte(c.lineBuf, '\n')
		if idx < 0 {
			return out
		}
		line := strings.TrimRight(string(c.lineBuf[:idx]), "\r")
		c.lineBuf = c.lineBuf[idx+1:]
		if c.streamBlocked {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			// Keep SSE event boundaries in order while tool-call deltas are held.
			if c.heldActive {
				c.held = append(c.held, line...)
				c.held = append(c.held, '\n')
			} else {
				out = append(out, line...)
				out = append(out, '\n')
			}
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			if c.heldActive {
				c.held = append(c.held, line...)
				c.held = append(c.held, '\n')
			} else {
				out = append(out, '\n')
			}
			continue
		}
		if data == "[DONE]" {
			out = c.releaseHeldLocked(out)
			out = append(out, line...)
			out = append(out, '\n')
			continue
		}
		c.scanSSEDataLocked(data)
		if args, ok := toolCallArguments(data); ok {
			c.held = append(c.held, line...)
			c.held = append(c.held, '\n')
			c.heldArgs.WriteString(args)
			c.heldActive = true
			continue
		}
		if c.heldActive && isStreamFinish(data) {
			out = c.releaseHeldLocked(out)
		}
		out = append(out, line...)
		out = append(out, '\n')
	}
}

// releaseHeldLocked applies the guardrail verdict to buffered tool-call deltas.
func (c *usageCapture) releaseHeldLocked(out []byte) []byte {
	if !c.heldActive {
		return out
	}
	blocked := c.streamGuard != nil && c.streamGuard(c.heldArgs.String())
	c.heldActive = false
	c.heldArgs.Reset()
	held := c.held
	c.held = nil
	if !blocked {
		return append(out, held...)
	}
	c.streamBlocked = true
	out = append(out, "data: {\"error\":{\"code\":\"guardrail_blocked\",\"message\":\"tool call blocked by content policy\"}}\n\n"...)
	out = append(out, "data: [DONE]\n\n"...)
	return out
}

// scanSSEDataLocked extracts usage from a parsed SSE data payload.
func (c *usageCapture) scanSSEDataLocked(data string) {
	var chunk map[string]any
	if json.Unmarshal([]byte(data), &chunk) != nil {
		return
	}
	if u, ok := chunk["usage"].(map[string]any); ok && len(u) > 0 {
		c.sseUsage = u
	}
	// Anthropic streaming: usage is nested inside message
	if msg, ok := chunk["message"].(map[string]any); ok {
		if u, ok := msg["usage"].(map[string]any); ok && len(u) > 0 {
			c.sseUsage = u
		}
	}
	// Responses streaming: capture the response id from response.created/completed events.
	if kind, _ := chunk["type"].(string); kind == "response.created" || kind == "response.completed" {
		if resp, ok := chunk["response"].(map[string]any); ok {
			if id, _ := resp["id"].(string); id != "" {
				c.responseID = id
			}
		}
	}
}

// toolCallArguments collects tool-call arguments from an SSE data payload
// (OpenAI tool_calls / function_call, Anthropic partial_json).
func toolCallArguments(data string) (string, bool) {
	var chunk map[string]any
	if json.Unmarshal([]byte(data), &chunk) != nil {
		return "", false
	}
	var args strings.Builder
	if !collectArgumentStrings(chunk, &args) {
		return "", false
	}
	return args.String(), true
}

func collectArgumentStrings(v any, out *strings.Builder) bool {
	found := false
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if s, ok := val.(string); ok {
				if k == "arguments" || k == "partial_json" {
					out.WriteString(s)
					found = true
				}
				continue
			}
			if collectArgumentStrings(val, out) {
				found = true
			}
		}
	case []any:
		for _, item := range t {
			if collectArgumentStrings(item, out) {
				found = true
			}
		}
	}
	return found
}

// isStreamFinish reports whether an SSE data payload terminates the generation.
func isStreamFinish(data string) bool {
	var chunk map[string]any
	if json.Unmarshal([]byte(data), &chunk) != nil {
		return false
	}
	if hasFinishReason(chunk) {
		return true
	}
	if t, ok := chunk["type"].(string); ok {
		switch t {
		case "message_stop", "response.completed", "response.output_item.done":
			return true
		}
	}
	return false
}

func hasFinishReason(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == "finish_reason" && val != nil {
				return true
			}
			if hasFinishReason(val) {
				return true
			}
		}
	case []any:
		for _, item := range t {
			if hasFinishReason(item) {
				return true
			}
		}
	}
	return false
}

// usageSnapshot returns the captured status code, TTFT, and usage object. For non-streaming responses it additionally returns the body.
func (c *usageCapture) usageSnapshot() (status int, ttftMs int64, usageObj map[string]any, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status = c.status
	if status == 0 {
		status = http.StatusOK
	}
	ttftMs = c.ttftMs
	if c.stream {
		return status, ttftMs, c.sseUsage, nil
	}
	body = c.raw.Bytes()
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		if u, ok := m["usage"].(map[string]any); ok && len(u) > 0 {
			usageObj = u
		}
		// Responses non-streaming response: the id looks like resp_xxx.
		if id, _ := m["id"].(string); strings.HasPrefix(id, "resp_") {
			c.responseID = id
		}
	}
	return status, ttftMs, usageObj, body
}

// ResponseID returns the captured Responses response id (for local continuation binding).
func (c *usageCapture) ResponseID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.responseID
}

// usageMeta describes the accounting context of a single request.
type usageMeta struct {
	ChannelID   string
	ChannelName string
	Model       string
	// Provider is the provider type of the actually hit channel, used to select cache token semantics.
	Provider string
	Headers  http.Header
	// When Always is true, record a request count even if the response has no usage field.
	Always bool
	// FallbackInputTokens is the fallback estimate of input tokens when the response has no usage (e.g. rerank document tokens).
	FallbackInputTokens int64
	// P0-3 local project/cost center attribution
	ProjectID  string
	CostCenter string
	// FreeChannel: the serving channel is a Token-market free
	// channel; the usage record costs 0 (R2-11).
	FreeChannel bool
	// Token Market reconciliation attribution (P0): grant + relay
	// billing request id for market calls; empty for local traffic.
	GrantID        string
	RelayRequestID string
}

// recordUsage writes the captured usage to the accounting service; it records only on successful responses (status < 400).
// It returns the recorded input+output token count and the USD cost (0 when not recorded),
// used by the limiter for TPM accounting and by the per-key quota deduction respectively.
func (c *usageCapture) recordUsage(svc *usage.Service, meta usageMeta) (int64, float64) {
	if svc == nil {
		return 0, 0
	}
	status, ttftMs, usageObj, _ := c.usageSnapshot()
	if status >= http.StatusBadRequest {
		return 0, 0
	}
	if usageObj == nil && !meta.Always {
		return 0, 0
	}
	if ttftMs < 0 {
		ttftMs = 0
	}

	c.mu.Lock()
	latencyMs := time.Since(c.start).Milliseconds()
	c.mu.Unlock()

	detail := usage.UsageDetail{
		ChannelID:   meta.ChannelID,
		ChannelName: meta.ChannelName,
		Model:       meta.Model,
		TTFTMs:      ttftMs,
		LatencyMs:   latencyMs,
	}
	if usageObj != nil {
		raw := usage.UsageRaw{
			InputTokens:  tokenValue(usageObj, "prompt_tokens", "input_tokens"),
			OutputTokens: tokenValue(usageObj, "completion_tokens", "output_tokens"),
		}
		raw.CacheReadTokens, raw.CacheWriteTokens, raw.ReasoningTokens, _ = usage.ParseTokenBreakdown(usageObj)
		raw.CacheWrite5mTokens, raw.CacheWrite1hTokens = usage.ParseCacheWriteTTL(usageObj)
		if st, ok := usageObj["service_tier"].(string); ok {
			raw.ServiceTier = st
		}
		// Determine cache semantics from the actually used channel provider: OpenAI's prompt_tokens includes cache hits,
		// while Anthropic's input_tokens excludes cache; the normalization logic is centralized in one function.
		provider := meta.Provider
		if provider == "" && isAnthropicUsage(usageObj) {
			provider = "anthropic"
		}
		detail = usage.NormalizeUsage(provider, raw)
		detail.ChannelID = meta.ChannelID
		detail.ChannelName = meta.ChannelName
		detail.Model = meta.Model
		detail.TTFTMs = ttftMs
		detail.LatencyMs = latencyMs
	} else if meta.FallbackInputTokens > 0 {
		detail.InputTokens = meta.FallbackInputTokens
	}

	detail.FreeChannel = meta.FreeChannel
	detail.RateLimitRemaining, detail.RateLimitLimit, detail.RateLimitReset = usage.ExtractRateLimitHeaders(meta.Headers)
	// P0-3 local project/cost center attribution
	detail.ProjectID = meta.ProjectID
	detail.CostCenter = meta.CostCenter
	detail.GrantID = meta.GrantID
	detail.RelayRequestID = meta.RelayRequestID
	// ENH-9 T4: Agent / session attribution, for aggregating usage and cost by Agent.
	if meta.Headers != nil {
		detail.AgentID = strings.TrimSpace(meta.Headers.Get("X-Agent-Id"))
		detail.SessionID = strings.TrimSpace(meta.Headers.Get("X-Session-Id"))
	}
	costUSD := svc.RecordUsageV2(detail)
	return detail.InputTokens + detail.OutputTokens, costUSD
}

// isAnthropicUsage reports whether usage uses Anthropic semantics (input_tokens excludes cache tokens).
func isAnthropicUsage(usageObj map[string]any) bool {
	if _, ok := usageObj["prompt_tokens"]; ok {
		return false
	}
	_, ok := usageObj["input_tokens"]
	return ok
}

func tokenValue(usageObj map[string]any, keys ...string) int64 {
	for _, k := range keys {
		switch v := usageObj[k].(type) {
		case float64:
			return int64(v)
		case int64:
			return v
		}
	}
	return 0
}
