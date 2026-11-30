package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestNewServiceFromHomeDir 覆盖 NewService 的完整初始化路径（读取默认路径、
// 初始化默认定价并落盘）。通过 t.Setenv 把 HOME 指向临时目录，避免污染真实用户目录。
func TestNewServiceFromHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	svc := NewService()
	if len(svc.ListPricing()) == 0 {
		t.Fatal("expected default pricing to be initialized by NewService")
	}
	file := filepath.Join(home, ".seasagi", "usage_records.json")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("expected usage file under HOME: %v", err)
	}
}

// TestLoadEmptyFile 覆盖 load 遇到空文件时提前返回的分支。
func TestLoadEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatalf("seed empty file: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	svc.load()
	if len(svc.GetAllRecords()) != 0 {
		t.Fatal("expected no records from an empty file")
	}
}

// TestLoadMalformedFile 覆盖 JSONL 与旧版快照都无法解析时的分支。
func TestLoadMalformedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatalf("seed malformed file: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	svc.load()
	if len(svc.GetAllRecords()) != 0 {
		t.Fatal("expected no records from a malformed file")
	}
}

// TestLoadBackfillsUSDFromMicro 覆盖 normalizeRecordCost 在只有 cost_micro 时反算 CostUSD 的分支。
func TestLoadBackfillsUSDFromMicro(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	line := `{"record":{"timestamp":"2025-01-01T00:00:00Z","channel_id":"c","model":"gpt-4o","cost_micro":1500000}}`
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	svc.load()
	recs := svc.GetAllRecords()
	if len(recs) != 1 {
		t.Fatalf("expected 1 record, got %d", len(recs))
	}
	if recs[0].CostUSD != 1.5 {
		t.Fatalf("expected CostUSD backfilled to 1.5, got %v", recs[0].CostUSD)
	}
}

// TestGetAgentUsageAggregates 覆盖按 agent/session 聚合以及对无 AgentID 记录的跳过逻辑。
func TestGetAgentUsageAggregates(t *testing.T) {
	svc := newTestService(t)
	svc.mu.Lock()
	svc.records = append(svc.records,
		UsageRecord{AgentID: "a1", SessionID: "s1", RequestCount: 2, InputTokens: 10, OutputTokens: 5, CostMicro: 1000},
		UsageRecord{AgentID: "a1", SessionID: "s1", RequestCount: 1, InputTokens: 20, OutputTokens: 10, CostMicro: 2000},
		UsageRecord{AgentID: "a2", RequestCount: 1, InputTokens: 5, OutputTokens: 2, CostMicro: 500},
		UsageRecord{ChannelID: "no-agent", RequestCount: 1},
	)
	svc.mu.Unlock()

	out := svc.GetAgentUsage()
	if len(out) != 2 {
		t.Fatalf("expected 2 agent buckets, got %d", len(out))
	}
	var a1 *AgentUsage
	for i := range out {
		if out[i].AgentID == "a1" {
			a1 = &out[i]
		}
	}
	if a1 == nil {
		t.Fatal("expected an a1 bucket")
	}
	if a1.Requests != 3 || a1.InputTokens != 30 || a1.OutputTokens != 15 || a1.CostMicro != 3000 {
		t.Fatalf("unexpected a1 aggregate: %+v", *a1)
	}
	if a1.CostUSD != MicroToUSD(3000) {
		t.Fatalf("expected CostUSD derived from micro, got %v", a1.CostUSD)
	}
}

// TestRecordUsageV2OutputSplitAndCompaction 覆盖输出拆分路径以及在追加阈值时触发的全量落盘。
func TestRecordUsageV2OutputSplitAndCompaction(t *testing.T) {
	svc := newTestService(t)
	// 有 NonReasoningOutput + ReasoningTokens 时走输出拆分分支。
	svc.RecordUsageV2(UsageDetail{
		Model:              "gpt-4o",
		InputTokens:        1000,
		NonReasoningOutput: 600,
		ReasoningTokens:    400,
	})

	// 把已追加计数推到阈值，下一次记录会触发 compress(persist)。
	svc.mu.Lock()
	svc.appended = maxRecords
	svc.mu.Unlock()
	svc.RecordUsageV2(UsageDetail{Model: "gpt-4o", InputTokens: 1, OutputTokens: 1})

	recs := svc.GetAllRecords()
	if len(recs) != 2 {
		t.Fatalf("expected 2 records, got %d", len(recs))
	}
	if recs[0].OutputTokens != 1000 {
		t.Fatalf("expected output total 1000 from split, got %d", recs[0].OutputTokens)
	}
}

// TestWarnUnknownOnceDeduplicates 覆盖同一未知模型只告警一次的分支。
func TestWarnUnknownOnceDeduplicates(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("", "", "dedupe-unknown", 10, 5)
	svc.RecordUsage("", "", "dedupe-unknown", 10, 5)

	svc.mu.RLock()
	n := len(svc.warnedUnknown)
	svc.mu.RUnlock()
	if n != 1 {
		t.Fatalf("expected exactly 1 warned model, got %d", n)
	}
}

// TestGetHourlyUsageDefaultsAndSkips 覆盖 hours<=0 的默认值、时间解析失败与超出窗口的跳过逻辑。
func TestGetHourlyUsageDefaultsAndSkips(t *testing.T) {
	svc := newTestService(t)
	now := time.Now().UTC().Format(time.RFC3339)
	svc.mu.Lock()
	svc.records = append(svc.records,
		UsageRecord{Timestamp: "not-a-time", RequestCount: 1},
		UsageRecord{Timestamp: "2000-01-01T00:00:00Z", RequestCount: 1},
		UsageRecord{Timestamp: now, RequestCount: 1},
	)
	svc.mu.Unlock()

	got := svc.GetHourlyUsage(0) // hours<=0 时回到默认 24
	if len(got) != 24 {
		t.Fatalf("expected 24 buckets by default, got %d", len(got))
	}
}

// TestPurgeBeforeSortsRemaining 覆盖清理后对剩余记录排序的比较分支。
func TestPurgeBeforeSortsRemaining(t *testing.T) {
	svc := newTestService(t)
	now := time.Now()
	svc.mu.Lock()
	svc.records = append(svc.records,
		UsageRecord{Timestamp: now.Format(time.RFC3339), ChannelID: "b", RequestCount: 1},
		UsageRecord{Timestamp: now.Add(-time.Hour).Format(time.RFC3339), ChannelID: "a", RequestCount: 1},
	)
	svc.mu.Unlock()

	if removed := svc.PurgeBefore(7); removed != 0 {
		t.Fatalf("expected 0 removed, got %d", removed)
	}
	recs := svc.GetAllRecords()
	if len(recs) != 2 || recs[0].ChannelID != "a" {
		t.Fatalf("expected records sorted ascending by timestamp, got %+v", recs)
	}
}

// TestAppendRecordLockedMkdirError 覆盖父目录创建失败（父路径为普通文件）的分支。
func TestAppendRecordLockedMkdirError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed blocker file: %v", err)
	}
	svc := &Service{
		records: make([]UsageRecord, 0),
		pricing: make([]ModelPricing, 0),
		path:    filepath.Join(blocker, "usage_records.json"),
	}
	svc.RecordUsage("c", "n", "gpt-4o", 1, 1)
	if len(svc.GetAllRecords()) != 1 {
		t.Fatal("record should still be kept in memory when the file cannot be created")
	}
}

// TestAppendRecordLockedOpenError 覆盖目标路径是目录导致 OpenFile 失败的分支。
func TestAppendRecordLockedOpenError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "as_dir")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: target}
	svc.RecordUsage("c", "n", "gpt-4o", 1, 1)
	if len(svc.GetAllRecords()) != 1 {
		t.Fatal("record should still be kept in memory when the path is a directory")
	}
}

// TestPersistMkdirError 覆盖 persist 创建目录失败的分支。
func TestPersistMkdirError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed blocker file: %v", err)
	}
	svc := &Service{
		records: make([]UsageRecord, 0),
		pricing: []ModelPricing{USDPricing("m", 1, 1)},
		path:    filepath.Join(blocker, "usage_records.json"),
	}
	svc.persist() // 不应 panic
}

// TestPersistWriteError 覆盖 persist 写临时文件失败（目录只读）的分支。
func TestPersistWriteError(t *testing.T) {
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })

	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: filepath.Join(ro, "usage_records.json")}
	svc.persist() // 不应 panic
	if _, err := os.Stat(svc.path); err == nil {
		t.Fatal("expected the usage file not to be written into a read-only directory")
	}
}

// TestPersistRenameError 覆盖 persist 将临时文件重命名到目录路径失败的分支。
func TestPersistRenameError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "as_dir")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: target}
	svc.persist() // rename 到已存在的目录应失败，不应 panic
}

// TestModelPricingUnmarshalInvalid 覆盖 UnmarshalJSON 内部 json 解析失败的分支。
// 传入合法但非对象的 JSON（数组），使自定义 UnmarshalJSON 被调用后再在内部解码失败。
func TestModelPricingUnmarshalInvalid(t *testing.T) {
	var p ModelPricing
	if err := json.Unmarshal([]byte("[]"), &p); err == nil {
		t.Fatal("expected error for non-object pricing JSON")
	}
}

// TestModelPricingUnmarshalOptionalAndClamp 覆盖可选微单位字段存在时的转换以及负数钳制为 0。
func TestModelPricingUnmarshalOptionalAndClamp(t *testing.T) {
	var p ModelPricing
	raw := `{"model":"m","input_micro_per_1m":-5,"cache_read_micro_per_1m":123,"reasoning_micro_per_1m":456}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if p.InputMicroPer1M != 0 {
		t.Fatalf("expected negative input micro clamped to 0, got %d", p.InputMicroPer1M)
	}
	if p.CacheReadMicroPer1M != 123 || p.ReasoningMicroPer1M != 456 {
		t.Fatalf("optional micro fields not parsed: %+v", p)
	}
}

// TestUSDToMicroNonPositive 覆盖 USDToMicro 对非正输入的 0 返回。
func TestUSDToMicroNonPositive(t *testing.T) {
	if got := USDToMicro(0); got != 0 {
		t.Fatalf("expected 0 for zero USD, got %d", got)
	}
	if got := USDToMicro(-1); got != 0 {
		t.Fatalf("expected 0 for negative USD, got %d", got)
	}
}

// TestEstimateCostMicroBranches 覆盖 EstimateCostMicro 已知/未知模型，以及
// cacheWrite1hRateMicro 回退到 5 分钟价、reasoningRateMicro 使用显式推理价的分支。
func TestEstimateCostMicroBranches(t *testing.T) {
	// 已知模型：gpt-4o 输入 2.5/M。
	if got := EstimateCostMicro("gpt-4o", 1_000_000, 0); got != 2_500_000 {
		t.Fatalf("expected 2500000 micro for gpt-4o input, got %d", got)
	}
	// 未知模型回退到 1.0/M。
	if got := EstimateCostMicro("no-such-model", 1_000_000, 0); got != 1_000_000 {
		t.Fatalf("expected fallback 1000000 micro, got %d", got)
	}

	// 1h 缓存写没有单独价格时回退到 5m 价（1.25x 输入），推理使用显式推理价。
	p := ModelPricing{
		InputMicroPer1M:     2_500_000,
		OutputMicroPer1M:    10_000_000,
		ReasoningMicroPer1M: 20_000_000,
	}
	d := UsageDetail{UncachedInputTokens: 1_000_000, CacheWrite1hTokens: 1_000_000, ReasoningTokens: 1_000_000}
	// 2.5（未缓存输入） + 3.125（1h 缓存写回退 5m 价） + 20（显式推理价） = 25.625
	const want int64 = 2_500_000 + 3_125_000 + 20_000_000
	if got := estimateCostMicro(d, p); got != want {
		t.Fatalf("expected %d micro, got %d", want, got)
	}
}

// TestNormalizeUsageUnknownVendorIsInclusive 覆盖 isCacheInclusiveProvider 末尾
// 对未知且非空的供应商返回 true 的分支。
func TestNormalizeUsageUnknownVendorIsInclusive(t *testing.T) {
	d := NormalizeUsage("some-unknown-vendor", UsageRaw{InputTokens: 100, CacheReadTokens: 40})
	if d.UncachedInputTokens != 60 {
		t.Fatalf("expected cache-inclusive semantics (uncached=60), got %d", d.UncachedInputTokens)
	}
}

// TestParseCacheWriteTTLNonMap 覆盖 cache_creation 不是对象时的提前返回分支。
func TestParseCacheWriteTTLNonMap(t *testing.T) {
	if a, b := ParseCacheWriteTTL(map[string]any{"cache_creation": "nope"}); a != 0 || b != 0 {
		t.Fatalf("expected zeros for non-map cache_creation, got (%d,%d)", a, b)
	}
}

// TestExtractRateLimitHeadersNonNumericReset 覆盖 parseIntSafe64 在遇到非数字字符时提前结束的分支。
func TestExtractRateLimitHeadersNonNumericReset(t *testing.T) {
	_, _, reset := ExtractRateLimitHeaders(map[string][]string{"x-ratelimit-reset": {"abc"}})
	if reset != 0 {
		t.Fatalf("expected reset 0 for non-numeric value, got %d", reset)
	}
}
