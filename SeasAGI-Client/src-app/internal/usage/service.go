package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// maxRecords caps how many in-memory records are retained; the oldest are
// dropped once the cap is exceeded (and the file is compacted periodically).
const maxRecords = 10000

// usageCompactBytes 是追加日志的磁盘体积上限，超过后立即压缩。
const usageCompactBytes = 8 << 20

// Fallback pricing (USD per 1M tokens) used when a model is not present in the
// pricing table. The record is flagged via UsageRecord.CostEstimated.
const (
	fallbackInputPricePer1M  = 1.0
	fallbackOutputPricePer1M = 1.0
)

// Cache token price ratios applied to the model's input price. Providers bill
// prompt-cache reads at a steep discount and cache writes at a premium.
const (
	cacheReadPriceRatio  = 0.1
	cacheWritePriceRatio = 1.25
)

type UsageRecord struct {
	Timestamp    string `json:"timestamp"`
	ChannelID    string `json:"channel_id"`
	ChannelName  string `json:"channel_name"`
	Model        string `json:"model"`
	RequestCount int    `json:"request_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	// CostMicro 是权威成本（整数微美元）；CostUSD 仅为展示与旧调用方保留。
	CostMicro int64   `json:"cost_micro"`
	CostUSD   float64 `json:"cost_usd"`
	// CostEstimated is true when the model was not found in the pricing table and
	// a fallback price was applied.
	CostEstimated bool `json:"cost_estimated,omitempty"`
	// BillingSkipped 表示未知模型在 reject 策略下拒绝计费，成本记为 0。
	BillingSkipped bool `json:"billing_skipped,omitempty"`

	// Token v2 breakdown (P0-6)
	CacheReadTokens     int64  `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens    int64  `json:"cache_write_tokens,omitempty"`
	CacheWrite5mTokens  int64  `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens  int64  `json:"cache_write_1h_tokens,omitempty"`
	UncachedInputTokens int64  `json:"uncached_input_tokens,omitempty"`
	ReasoningTokens     int64  `json:"reasoning_tokens,omitempty"`
	NonReasoningOutput  int64  `json:"non_reasoning_output,omitempty"`
	UnclassifiedTokens  int64  `json:"unclassified_tokens,omitempty"`
	ImageTokens         int64  `json:"image_tokens,omitempty"`
	AudioTokens         int64  `json:"audio_tokens,omitempty"`
	TokenQuality        string `json:"token_quality,omitempty"` // complete/inconsistent/unclassified

	// Latency metrics (P0-7)
	TTFTMs    int64 `json:"ttft_ms,omitempty"`    // Time To First Token (streaming)
	LatencyMs int64 `json:"latency_ms,omitempty"` // Total request latency

	// Service tier (P0-8)
	ServiceTier string `json:"service_tier,omitempty"` // default/priority/auto

	// Response headers snapshot (P0-9)
	RateLimitRemaining int   `json:"rate_limit_remaining,omitempty"`
	RateLimitLimit     int   `json:"rate_limit_limit,omitempty"`
	RateLimitReset     int64 `json:"rate_limit_reset,omitempty"`

	// ENH-9 T4：Agent 归因（X-Agent-Id / X-Session-Id）。
	AgentID   string `json:"agent_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

type DailyUsage struct {
	Date              string                   `json:"date"`
	TotalRequests     int                      `json:"total_requests"`
	TotalInputTokens  int64                    `json:"total_input_tokens"`
	TotalOutputTokens int64                    `json:"total_output_tokens"`
	TotalCostMicro    int64                    `json:"total_cost_micro"`
	TotalCostUSD      float64                  `json:"total_cost_usd"`
	ByChannel         map[string]*ChannelUsage `json:"by_channel"`
}

type ChannelUsage struct {
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostMicro    int64   `json:"cost_micro"`
	CostUSD      float64 `json:"cost_usd"`
}

type UnknownModelPolicy string

const (
	// UnknownModelFallback 用兜底价计费并标记 CostEstimated，默认策略。
	UnknownModelFallback UnknownModelPolicy = "fallback"
	// UnknownModelReject 拒绝计费：记录仍然生成，但成本为 0 并标记 BillingSkipped。
	UnknownModelReject UnknownModelPolicy = "reject"
)

type Service struct {
	mu      sync.RWMutex
	records []UsageRecord
	pricing []ModelPricing
	policy  UnknownModelPolicy
	path    string
	// warnedUnknown 记录已经告警过的未知模型，避免每个请求重复刷日志。
	warnedUnknown map[string]struct{}
	// appended / appendedBytes 记录自上次全量压缩以来追加的条数与字节数，
	// 用于把「追加日志 + 定期压缩」的磁盘占用限制在有界范围内。
	appended      int
	appendedBytes int64
}

func NewService() *Service {
	homeDir, _ := os.UserHomeDir()
	path := filepath.Join(homeDir, ".seasagi", "usage_records.json")
	svc := &Service{
		records: make([]UsageRecord, 0),
		pricing: make([]ModelPricing, 0),
		policy:  UnknownModelFallback,
		path:    path,
	}
	svc.load()
	svc.initDefaultPricing()
	return svc
}

// persistLine is one line of the append-only usage log. Exactly one of the three
// fields is set per line.
type persistLine struct {
	Record  *UsageRecord   `json:"record,omitempty"`
	Pricing []ModelPricing `json:"pricing,omitempty"`
	Policy  string         `json:"unknown_model_policy,omitempty"`
}

// load reads the usage log. New files are JSONL (one persistLine per line); a
// legacy single-JSON snapshot ({records:[...],pricing:[...]}) is still accepted
// for backward compatibility.
func (s *Service) load() {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	// 使用记录视为私密数据，启动时收紧既有文件权限。
	_ = os.Chmod(s.path, 0o600)
	if len(data) == 0 {
		return
	}
	if records, pricing, policy, ok := parseJSONL(data); ok {
		s.records = records
		if len(pricing) > 0 {
			s.pricing = pricing
		}
		if policy != "" {
			s.policy = UnknownModelPolicy(policy)
		}
		return
	}
	// Legacy snapshot fallback.
	var loaded struct {
		Records []UsageRecord  `json:"records"`
		Pricing []ModelPricing `json:"pricing"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	s.records = loaded.Records
	for i := range s.records {
		s.records[i] = normalizeRecordCost(s.records[i])
	}
	s.pricing = loaded.Pricing
}

// parseJSONL decodes the whole file as JSONL. It returns ok=false (without side
// effects) as soon as any line is not a standalone JSON object, which signals a
// legacy pretty-printed snapshot.
func parseJSONL(data []byte) ([]UsageRecord, []ModelPricing, string, bool) {
	records := make([]UsageRecord, 0)
	var pricing []ModelPricing
	policy := ""
	sawLine := false
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var pl persistLine
		if err := json.Unmarshal(line, &pl); err != nil {
			return nil, nil, "", false
		}
		sawLine = true
		if pl.Record != nil {
			records = append(records, normalizeRecordCost(*pl.Record))
		}
		if len(pl.Pricing) > 0 {
			pricing = pl.Pricing
		}
		if pl.Policy != "" {
			policy = pl.Policy
		}
	}
	return records, pricing, policy, sawLine
}

// normalizeRecordCost 为旧记录补齐 CostMicro：历史文件只写 CostUSD，
// 加载时按展示值反推微单位，保证后续汇总不再依赖 float64。
func normalizeRecordCost(r UsageRecord) UsageRecord {
	if r.CostMicro == 0 && r.CostUSD != 0 {
		r.CostMicro = USDToMicro(r.CostUSD)
	}
	if r.CostUSD == 0 && r.CostMicro != 0 {
		r.CostUSD = MicroToUSD(r.CostMicro)
	}
	return r
}

// appendRecordLocked incrementally appends a single record to the log. The
// caller must hold s.mu.
func (s *Service) appendRecordLocked(record UsageRecord) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		logging.Warningf("usage: create dir for %s failed: %v", s.path, err)
		return
	}
	line, err := json.Marshal(persistLine{Record: &record})
	if err != nil {
		logging.Warningf("usage: marshal record failed: %v", err)
		return
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		logging.Warningf("usage: open %s for append failed: %v", s.path, err)
		return
	}
	defer f.Close()
	// 既有日志可能是旧版本以 0644 写入的，显式收紧权限。
	_ = os.Chmod(s.path, 0o600)
	if _, err := f.Write(append(line, '\n')); err != nil {
		logging.Warningf("usage: append record to %s failed: %v", s.path, err)
		return
	}
	s.appended++
	s.appendedBytes += int64(len(line) + 1)
}

// persist rewrites the whole log atomically (tmp file + rename). Used on
// initialisation, pricing changes, purge and compaction.
func (s *Service) persist() {
	var buf bytes.Buffer
	writeLine := func(pl persistLine) {
		line, err := json.Marshal(pl)
		if err != nil {
			logging.Warningf("usage: marshal persist line failed: %v", err)
			return
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	writeLine(persistLine{Pricing: s.pricing})
	if s.policy != "" && s.policy != UnknownModelFallback {
		writeLine(persistLine{Policy: string(s.policy)})
	}
	for i := range s.records {
		writeLine(persistLine{Record: &s.records[i]})
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		logging.Warningf("usage: create dir for %s failed: %v", s.path, err)
		return
	}
	tmpFile := s.path + ".tmp"
	if err := os.WriteFile(tmpFile, buf.Bytes(), 0o600); err != nil {
		logging.Warningf("usage: write temp file %s failed: %v", tmpFile, err)
		return
	}
	_ = os.Chmod(tmpFile, 0o600)
	if err := os.Rename(tmpFile, s.path); err != nil {
		logging.Warningf("usage: rename %s -> %s failed: %v", tmpFile, s.path, err)
		return
	}
	_ = os.Chmod(s.path, 0o600)
	s.appended = 0
	s.appendedBytes = 0
}

func (s *Service) GetUsageSummary() UsageSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	summary := UsageSummary{}
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	for _, r := range s.records {
		recordTime, _ := time.Parse(time.RFC3339, r.Timestamp)
		if recordTime.After(monthStart) {
			summary.MonthRequests += r.RequestCount
			summary.MonthInputTokens += r.InputTokens
			summary.MonthOutputTokens += r.OutputTokens
			summary.MonthCostMicro += r.CostMicro
			summary.MonthCostUSD += r.CostUSD
		}
	}
	return summary
}

func (s *Service) GetAllRecords() []UsageRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]UsageRecord, len(s.records))
	copy(result, s.records)
	return result
}

type UsageSummary struct {
	MonthRequests     int     `json:"month_requests"`
	MonthInputTokens  int64   `json:"month_input_tokens"`
	MonthOutputTokens int64   `json:"month_output_tokens"`
	MonthCostMicro    int64   `json:"month_cost_micro"`
	MonthCostUSD      float64 `json:"month_cost_usd"`
}

// AgentUsage 是按 Agent 维度聚合的用量（ENH-9 T4）。
type AgentUsage struct {
	AgentID      string  `json:"agent_id"`
	SessionID    string  `json:"session_id"`
	Requests     int     `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CostMicro    int64   `json:"cost_micro"`
	CostUSD      float64 `json:"cost_usd"`
}

// GetAgentUsage 按 agent_id（可再按 session_id）聚合用量，用于「按 Agent 计费」。
func (s *Service) GetAgentUsage() []AgentUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	type key struct{ agent, session string }
	agg := make(map[key]*AgentUsage)
	for _, r := range s.records {
		if r.AgentID == "" {
			continue
		}
		k := key{r.AgentID, r.SessionID}
		entry, ok := agg[k]
		if !ok {
			entry = &AgentUsage{AgentID: r.AgentID, SessionID: r.SessionID}
			agg[k] = entry
		}
		entry.Requests += r.RequestCount
		entry.InputTokens += r.InputTokens
		entry.OutputTokens += r.OutputTokens
		entry.CostMicro += r.CostMicro
	}
	out := make([]AgentUsage, 0, len(agg))
	for _, entry := range agg {
		entry.CostUSD = MicroToUSD(entry.CostMicro)
		out = append(out, *entry)
	}
	return out
}

// defaultPricing is the single source of truth for model prices. Entries are
// declared in USD per 1M tokens for readability and expanded into integer
// micro-USD by USDPricing; config.ModelCost derives its routing scalar from this
// table so the two price tables can no longer diverge.
var defaultPricing = []ModelPricing{
	USDPricing("gpt-4o", 2.5, 10),
	USDPricing("gpt-4o-mini", 0.15, 0.6),
	USDPricing("gpt-5", 5.0, 20),
	USDPricing("gpt-5-mini", 0.3, 1.2),
	USDPricing("gpt-5-nano", 0.1, 0.4),
	USDPricing("claude-sonnet-4-20250514", 3, 15),
	USDPricing("claude-opus-4-20250514", 15, 75),
	USDPricing("claude-4-sonnet", 4, 18),
	USDPricing("claude-4-opus", 18, 80),
	USDPricing("claude-haiku-3-5-20241022", 0.8, 4),
	USDPricing("gemini-2.5-pro", 1.25, 10),
	USDPricing("gemini-2.5-flash", 0.15, 0.6),
	USDPricing("deepseek-chat", 0.27, 1.1),
	USDPricing("deepseek-v4-pro", 0.5, 2.0),
	USDPricing("deepseek-v4-flash", 0.1, 0.4),
	USDPricing("glm-5", 0.5, 2.0),
	USDPricing("glm-5.1", 0.8, 3.0),
	USDPricing("kimi-2.5", 0.6, 2.5),
	USDPricing("kimi-2.6", 1.0, 4.0),
	USDPricing("minimax-m2.7", 0.4, 1.5),
}

// lookupIn finds the pricing entry for model using exact match first, then the
// longest prefix match (so "gpt-4o-mini-2024" resolves to gpt-4o-mini, not gpt-4o).
func lookupIn(pricing []ModelPricing, model string) (ModelPricing, bool) {
	for _, p := range pricing {
		if p.Model == model {
			return p, true
		}
	}
	var best ModelPricing
	bestLen := -1
	for _, p := range pricing {
		if strings.HasPrefix(model, p.Model) && len(p.Model) > bestLen {
			best = p
			bestLen = len(p.Model)
		}
	}
	if bestLen >= 0 {
		return best, true
	}
	return ModelPricing{}, false
}

// LookupPricing returns the canonical pricing entry for a model. It is used by
// other packages (e.g. config routing) so that all cost estimates share one table.
func LookupPricing(model string) (ModelPricing, bool) {
	return lookupIn(defaultPricing, model)
}

func (s *Service) initDefaultPricing() {
	if len(s.pricing) > 0 {
		return
	}
	s.pricing = append([]ModelPricing(nil), defaultPricing...)
	s.persist()
}

func (s *Service) RecordUsage(channelID, channelName, model string, inputTokens, outputTokens int64) {
	s.RecordUsageV2(UsageDetail{
		ChannelID:    channelID,
		ChannelName:  channelName,
		Model:        model,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	})
}

// UsageDetail carries the full v2 token breakdown and metrics for a single request.
type UsageDetail struct {
	ChannelID    string
	ChannelName  string
	Model        string
	InputTokens  int64
	OutputTokens int64

	// Token v2 breakdown
	CacheReadTokens     int64
	CacheWriteTokens    int64
	CacheWrite5mTokens  int64
	CacheWrite1hTokens  int64
	UncachedInputTokens int64
	ReasoningTokens     int64
	NonReasoningOutput  int64
	UnclassifiedTokens  int64
	ImageTokens         int64
	AudioTokens         int64

	// Latency
	TTFTMs    int64
	LatencyMs int64

	// Service tier
	ServiceTier string

	// Response headers
	RateLimitRemaining int
	RateLimitLimit     int
	RateLimitReset     int64

	// ENH-9 T4：Agent 归因
	AgentID   string
	SessionID string
}

// RecordUsageV2 records a request with full token v2 breakdown, TTFT, service tier,
// and response header snapshot. 返回本次记录的美元成本，供按 key 配额扣减使用。
func (s *Service) RecordUsageV2(detail UsageDetail) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	pricing, found := lookupIn(s.pricing, detail.Model)
	estimated := !found
	billingSkipped := false
	if !found {
		if s.effectivePolicy() == UnknownModelReject {
			// reject 策略：不为未知模型编造价格，成本记 0 并在记录上标记。
			billingSkipped = true
			s.warnUnknownOnce(detail.Model, "rejected for billing")
		} else {
			pricing = fallbackPricing(detail.Model)
			s.warnUnknownOnce(detail.Model, "billed with fallback price")
		}
	}

	costMicro := estimateCostMicro(detail, pricing)
	if billingSkipped {
		costMicro = 0
	}

	// Determine token quality (P0-10)
	quality := classifyTokenQuality(detail)

	inputTokens := detail.InputTokens
	outputTokens := detail.OutputTokens
	if inputTotal := detail.UncachedInputTokens + detail.CacheReadTokens + detail.CacheWriteTokens; inputTotal > 0 {
		inputTokens = inputTotal
	}
	if outputTotal := detail.NonReasoningOutput + detail.ReasoningTokens; outputTotal > 0 {
		outputTokens = outputTotal
	}

	record := UsageRecord{
		Timestamp:           time.Now().Format(time.RFC3339),
		ChannelID:           detail.ChannelID,
		ChannelName:         detail.ChannelName,
		Model:               detail.Model,
		RequestCount:        1,
		InputTokens:         inputTokens,
		OutputTokens:        outputTokens,
		CostMicro:           costMicro,
		CostUSD:             MicroToUSD(costMicro),
		CostEstimated:       estimated,
		BillingSkipped:      billingSkipped,
		CacheReadTokens:     detail.CacheReadTokens,
		CacheWriteTokens:    detail.CacheWriteTokens,
		CacheWrite5mTokens:  detail.CacheWrite5mTokens,
		CacheWrite1hTokens:  detail.CacheWrite1hTokens,
		UncachedInputTokens: detail.UncachedInputTokens,
		ReasoningTokens:     detail.ReasoningTokens,
		NonReasoningOutput:  detail.NonReasoningOutput,
		UnclassifiedTokens:  detail.UnclassifiedTokens,
		ImageTokens:         detail.ImageTokens,
		AudioTokens:         detail.AudioTokens,
		TokenQuality:        quality,
		TTFTMs:              detail.TTFTMs,
		LatencyMs:           detail.LatencyMs,
		ServiceTier:         detail.ServiceTier,
		RateLimitRemaining:  detail.RateLimitRemaining,
		RateLimitLimit:      detail.RateLimitLimit,
		RateLimitReset:      detail.RateLimitReset,
		AgentID:             detail.AgentID,
		SessionID:           detail.SessionID,
	}

	s.records = append(s.records, record)
	if len(s.records) > maxRecords {
		// 内存只保留最近 maxRecords 条；文件在下一次压缩时一并收敛。
		s.records = s.records[len(s.records)-maxRecords:]
	}
	// 增量追加：单条请求只写一行，避免每请求 O(n) 全量重写。
	s.appendRecordLocked(record)
	// 到达阈值后再做一次原子压缩，把磁盘条目数收敛回 maxRecords。
	if s.appended >= maxRecords || s.appendedBytes >= usageCompactBytes {
		s.persist()
	}
	return record.CostUSD
}

// effectivePolicy 把零值归一到默认的 fallback 策略。
func (s *Service) effectivePolicy() UnknownModelPolicy {
	if s.policy == UnknownModelReject {
		return UnknownModelReject
	}
	return UnknownModelFallback
}

// fallbackPricing 为未知模型构造兜底价格条目，保留记录可审计。
func fallbackPricing(model string) ModelPricing {
	return ModelPricing{
		Model:            model,
		InputMicroPer1M:  USDToMicro(fallbackInputPricePer1M),
		OutputMicroPer1M: USDToMicro(fallbackOutputPricePer1M),
	}
}

// warnUnknownOnce 对每个未知模型只告警一次，调用方需持有 s.mu。
func (s *Service) warnUnknownOnce(model, reason string) {
	if s.warnedUnknown == nil {
		s.warnedUnknown = make(map[string]struct{})
	}
	if _, ok := s.warnedUnknown[model]; ok {
		return
	}
	s.warnedUnknown[model] = struct{}{}
	logging.Warningf("usage: unknown model %q %s", model, reason)
}

// UnknownModelPolicy 返回当前未知模型计费策略。
func (s *Service) UnknownModelPolicy() UnknownModelPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.effectivePolicy()
}

// SetUnknownModelPolicy 设置未知模型计费策略并落盘；非法值返回错误且不修改。
func (s *Service) SetUnknownModelPolicy(policy UnknownModelPolicy) error {
	if policy != UnknownModelFallback && policy != UnknownModelReject {
		return fmt.Errorf("invalid unknown model policy %q", policy)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = policy
	s.persist()
	return nil
}

func (s *Service) GetDailyUsage(days int) []DailyUsage {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	result := make([]DailyUsage, 0, days)

	for i := days - 1; i >= 0; i-- {
		date := now.AddDate(0, 0, -i).Format("2006-01-02")
		daily := DailyUsage{
			Date:      date,
			ByChannel: make(map[string]*ChannelUsage),
		}

		for _, r := range s.records {
			if len(r.Timestamp) >= 10 && r.Timestamp[:10] == date {
				daily.TotalRequests += r.RequestCount
				daily.TotalInputTokens += r.InputTokens
				daily.TotalOutputTokens += r.OutputTokens
				daily.TotalCostMicro += r.CostMicro
				daily.TotalCostUSD += r.CostUSD

				ch, ok := daily.ByChannel[r.ChannelID]
				if !ok {
					ch = &ChannelUsage{}
					daily.ByChannel[r.ChannelID] = ch
				}
				ch.Requests += r.RequestCount
				ch.InputTokens += r.InputTokens
				ch.OutputTokens += r.OutputTokens
				ch.CostMicro += r.CostMicro
				ch.CostUSD += r.CostUSD
			}
		}
		result = append(result, daily)
	}

	return result
}

func (s *Service) GetTotalUsage() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var totalRequests int
	var totalInputTokens int64
	var totalOutputTokens int64
	var totalCostMicro int64
	var totalCostUSD float64

	for _, r := range s.records {
		totalRequests += r.RequestCount
		totalInputTokens += r.InputTokens
		totalOutputTokens += r.OutputTokens
		totalCostMicro += r.CostMicro
		totalCostUSD += r.CostUSD
	}

	return map[string]interface{}{
		"total_requests":      totalRequests,
		"total_input_tokens":  totalInputTokens,
		"total_output_tokens": totalOutputTokens,
		"total_cost_micro":    totalCostMicro,
		"total_cost_usd":      totalCostUSD,
		"record_count":        len(s.records),
	}
}

func (s *Service) ListPricing() []ModelPricing {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]ModelPricing, len(s.pricing))
	copy(result, s.pricing)
	return result
}

func (s *Service) SavePricing(pricing []ModelPricing) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pricing = pricing
	s.persist()
	return nil
}

func (s *Service) PurgeBefore(daysAgo int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -daysAgo).Format(time.RFC3339)
	original := len(s.records)
	filtered := make([]UsageRecord, 0, original)
	for _, r := range s.records {
		if r.Timestamp >= cutoff {
			filtered = append(filtered, r)
		}
	}
	s.records = filtered
	sort.Slice(s.records, func(i, j int) bool {
		return s.records[i].Timestamp < s.records[j].Timestamp
	})
	s.persist()
	return original - len(s.records)
}

type ModelStatsEntry struct {
	Model         string  `json:"model"`
	TotalRequests int     `json:"total_requests"`
	TotalErrors   int     `json:"total_errors"`
	AvgLatencyMs  float64 `json:"avg_latency_ms"`
	ErrorRate     float64 `json:"error_rate"`
}

func (s *Service) GetModelStats() []ModelStatsEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	byModel := make(map[string]*ModelStatsEntry)
	for _, r := range s.records {
		entry, ok := byModel[r.Model]
		if !ok {
			entry = &ModelStatsEntry{Model: r.Model}
			byModel[r.Model] = entry
		}
		entry.TotalRequests += r.RequestCount
	}
	if len(byModel) == 0 {
		return nil
	}
	result := make([]ModelStatsEntry, 0, len(byModel))
	for _, v := range byModel {
		if v.TotalRequests > 0 {
			v.ErrorRate = float64(v.TotalErrors) / float64(v.TotalRequests)
		}
		result = append(result, *v)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TotalRequests > result[j].TotalRequests
	})
	return result
}
