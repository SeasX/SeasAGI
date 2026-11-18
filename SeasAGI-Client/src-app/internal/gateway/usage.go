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

// maxCapturedBody 限制旁路采集的响应体字节数，避免大响应（图片/音频）占用过多内存。
const maxCapturedBody = 4 << 20

// usageCapture 在响应回写路径旁路采集用量信息：HTTP 状态码、TTFT、token 用量与限流快照。
// 它实现 http.ResponseWriter（并透传 Flush），不改变原有响应语义。
type usageCapture struct {
	http.ResponseWriter

	mu       sync.Mutex
	start    time.Time
	status   int
	ttftMs   int64 // -1 表示尚未收到首字节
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

// Flush 透传底层 http.Flusher，保持流式响应实时输出。
func (c *usageCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// scanSSELocked 逐行扫描 SSE 输出，提取携带 usage 的数据块（OpenAI 末尾块 / Anthropic message_start）。
// 调用方需持有 c.mu。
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
		// Anthropic 流式：usage 嵌套在 message 内
		if msg, ok := chunk["message"].(map[string]any); ok {
			if u, ok := msg["usage"].(map[string]any); ok && len(u) > 0 {
				c.sseUsage = u
			}
		}
	}
}

// usageSnapshot 返回采集到的状态码、TTFT、用量对象。非流式响应额外返回响应体。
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

// usageMeta 描述一次请求的记账上下文。
type usageMeta struct {
	ChannelID   string
	ChannelName string
	Model       string
	// Provider 是实际命中渠道的厂商类型，用于选择缓存 token 语义。
	Provider string
	Headers  http.Header
	// Always 为 true 时，即使响应中没有 usage 字段也记录一次请求计数。
	Always bool
	// FallbackInputTokens 在响应无 usage 时作为输入 token 的兜底估算（如 rerank 的文档 token）。
	FallbackInputTokens int64
}

// recordUsage 将采集到的用量写入记账服务；仅在成功响应（状态码 < 400）时记录。
// 返回本次记录的输入+输出 token 数与美元成本（未记录时为 0），
// 分别供限流器 TPM 计量和按 key 配额扣减使用。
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
		// 以实际使用的渠道厂商判定缓存语义：OpenAI 的 prompt_tokens 含缓存命中，
		// Anthropic 的 input_tokens 不含缓存；归一化逻辑集中在一个函数里。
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
	// ENH-9 T4：Agent / 会话归因，供按 Agent 聚合用量与成本。
	if meta.Headers != nil {
		detail.AgentID = strings.TrimSpace(meta.Headers.Get("X-Agent-Id"))
		detail.SessionID = strings.TrimSpace(meta.Headers.Get("X-Session-Id"))
	}
	costUSD := svc.RecordUsageV2(detail)
	return detail.InputTokens + detail.OutputTokens, costUSD
}

// isAnthropicUsage 判断 usage 是否为 Anthropic 语义（input_tokens 不含缓存 token）。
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
