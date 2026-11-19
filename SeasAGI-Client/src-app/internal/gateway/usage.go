package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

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
}

func newUsageCapture(w http.ResponseWriter, stream bool) *usageCapture {
	return &usageCapture{ResponseWriter: w, start: time.Now(), ttftMs: -1, stream: stream}
}

func (c *usageCapture) WriteHeader(status int) {
	c.mu.Lock()
	c.status = status
	c.mu.Unlock()
	c.ResponseWriter.WriteHeader(status)
}

func (c *usageCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.ttftMs < 0 {
		c.ttftMs = time.Since(c.start).Milliseconds()
	}
	if c.stream {
		c.scanSSELocked(p)
	} else if c.raw.Len() < maxCapturedBody {
		remaining := maxCapturedBody - c.raw.Len()
		if remaining > len(p) {
			remaining = len(p)
		}
		c.raw.Write(p[:remaining])
	}
	c.mu.Unlock()
	return c.ResponseWriter.Write(p)
}

// Flush passes through the underlying http.Flusher to keep streaming responses outputting in real time.
func (c *usageCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// scanSSELocked scans the SSE output line by line and extracts data chunks carrying usage (OpenAI final chunk / Anthropic message_start).
// The caller must hold c.mu.
func (c *usageCapture) scanSSELocked(p []byte) {
	c.lineBuf = append(c.lineBuf, p...)
	for {
		idx := bytes.IndexByte(c.lineBuf, '\n')
		if idx < 0 {
			return
		}
		line := strings.TrimRight(string(c.lineBuf[:idx]), "\r")
		c.lineBuf = c.lineBuf[idx+1:]
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk map[string]any
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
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
	}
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
	}
	return status, ttftMs, usageObj, body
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

	detail.RateLimitRemaining, detail.RateLimitLimit, detail.RateLimitReset = usage.ExtractRateLimitHeaders(meta.Headers)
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
