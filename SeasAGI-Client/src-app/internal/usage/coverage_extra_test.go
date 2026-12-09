package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestNewServiceFromHomeDir covers NewService's full initialization path (reading the default path,
// initializing the default pricing and persisting). t.Setenv points HOME to a temp directory, avoiding polluting the real user directory.
func TestNewServiceFromHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	svc := NewService()
	if len(svc.ListPricing()) == 0 {
		t.Fatal("expected default pricing to be initialized by NewService")
	}
	file := filepath.Join(home, ".seasagi", "usage_records.json")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("expected usage file under HOME: %v", err)
	}
}

// TestLoadEmptyFile covers the branch where load returns early on an empty file.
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

// TestLoadMalformedFile covers the branch where neither the JSONL nor the legacy snapshot can be parsed.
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

// TestLoadBackfillsUSDFromMicro covers the branch where normalizeRecordCost back-computes CostUSD when only cost_micro is present.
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

// TestGetAgentUsageAggregates covers aggregation by agent/session and the skip logic for records without an AgentID.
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

// TestRecordUsageV2OutputSplitAndCompaction covers the output split path and the full persist triggered when the append threshold is reached.
func TestRecordUsageV2OutputSplitAndCompaction(t *testing.T) {
	svc := newTestService(t)
	// With NonReasoningOutput + ReasoningTokens, the output split branch is taken.
	svc.RecordUsageV2(UsageDetail{
		Model:              "gpt-4o",
		InputTokens:        1000,
		NonReasoningOutput: 600,
		ReasoningTokens:    400,
	})

	// Push the appended count to the threshold, so the next record triggers compress(persist).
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

// TestWarnUnknownOnceDeduplicates covers the branch where the same unknown model warns only once.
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

// TestGetHourlyUsageDefaultsAndSkips covers the hours<=0 default, time parse failures, and skip logic beyond the window.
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

	got := svc.GetHourlyUsage(0) // hours<=0 falls back to the default 24
	if len(got) != 24 {
		t.Fatalf("expected 24 buckets by default, got %d", len(got))
	}
}

// TestPurgeBeforeSortsRemaining covers the comparison branch that sorts the remaining records after cleanup.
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

// TestAppendRecordLockedMkdirError covers the branch where parent directory creation fails (the parent path is a regular file).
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

// TestAppendRecordLockedOpenError covers the branch where the target path is a directory causing OpenFile to fail.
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

// TestPersistMkdirError covers the branch where persist fails to create the directory.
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
	svc.persist() // should not panic
}

// TestPersistWriteError covers the branch where persist fails to write the temp file (directory read-only).
func TestPersistWriteError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only directories do not block writes on Windows")
	}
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
	svc.persist() // should not panic
	if _, err := os.Stat(svc.path); err == nil {
		t.Fatal("expected the usage file not to be written into a read-only directory")
	}
}

// TestPersistRenameError covers the branch where persist fails to rename the temp file to the directory path.
func TestPersistRenameError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "as_dir")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: target}
	svc.persist() // renaming to an existing directory should fail, should not panic
}

// TestModelPricingUnmarshalInvalid covers the branch where the internal JSON parsing in UnmarshalJSON fails.
// Pass valid but non-object JSON (an array), so the custom UnmarshalJSON is called and then the internal decode fails.
func TestModelPricingUnmarshalInvalid(t *testing.T) {
	var p ModelPricing
	if err := json.Unmarshal([]byte("[]"), &p); err == nil {
		t.Fatal("expected error for non-object pricing JSON")
	}
}

// TestModelPricingUnmarshalOptionalAndClamp covers the conversion when the optional micro-unit fields are present and clamping negative numbers to 0.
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

// TestUSDToMicroNonPositive covers USDToMicro returning 0 for non-positive input.
func TestUSDToMicroNonPositive(t *testing.T) {
	if got := USDToMicro(0); got != 0 {
		t.Fatalf("expected 0 for zero USD, got %d", got)
	}
	if got := USDToMicro(-1); got != 0 {
		t.Fatalf("expected 0 for negative USD, got %d", got)
	}
}

// TestEstimateCostMicroBranches covers EstimateCostMicro's known/unknown models, plus
// cacheWrite1hRateMicro falling back to the 5-minute price and reasoningRateMicro using the explicit reasoning price.
func TestEstimateCostMicroBranches(t *testing.T) {
	// Known model: gpt-4o input 2.5/M.
	if got := EstimateCostMicro("gpt-4o", 1_000_000, 0); got != 2_500_000 {
		t.Fatalf("expected 2500000 micro for gpt-4o input, got %d", got)
	}
	// Unknown model falls back to 1.0/M.
	if got := EstimateCostMicro("no-such-model", 1_000_000, 0); got != 1_000_000 {
		t.Fatalf("expected fallback 1000000 micro, got %d", got)
	}

	// When the 1h cache write has no separate price, fall back to the 5m price (1.25x input); reasoning uses the explicit reasoning price.
	p := ModelPricing{
		InputMicroPer1M:     2_500_000,
		OutputMicroPer1M:    10_000_000,
		ReasoningMicroPer1M: 20_000_000,
	}
	d := UsageDetail{UncachedInputTokens: 1_000_000, CacheWrite1hTokens: 1_000_000, ReasoningTokens: 1_000_000}
	// 2.5 (uncached input) + 3.125 (1h cache write fallback to 5m price) + 20 (explicit reasoning price) = 25.625
	const want int64 = 2_500_000 + 3_125_000 + 20_000_000
	if got := estimateCostMicro(d, p); got != want {
		t.Fatalf("expected %d micro, got %d", want, got)
	}
}

// TestNormalizeUsageUnknownVendorIsInclusive covers the branch at the end of isCacheInclusiveProvider
// returning true for an unknown and non-empty vendor.
func TestNormalizeUsageUnknownVendorIsInclusive(t *testing.T) {
	d := NormalizeUsage("some-unknown-vendor", UsageRaw{InputTokens: 100, CacheReadTokens: 40})
	if d.UncachedInputTokens != 60 {
		t.Fatalf("expected cache-inclusive semantics (uncached=60), got %d", d.UncachedInputTokens)
	}
}

// TestParseCacheWriteTTLNonMap covers the early-return branch when cache_creation is not an object.
func TestParseCacheWriteTTLNonMap(t *testing.T) {
	if a, b := ParseCacheWriteTTL(map[string]any{"cache_creation": "nope"}); a != 0 || b != 0 {
		t.Fatalf("expected zeros for non-map cache_creation, got (%d,%d)", a, b)
	}
}

// TestExtractRateLimitHeadersNonNumericReset covers the branch where parseIntSafe64 ends early on a non-numeric character.
func TestExtractRateLimitHeadersNonNumericReset(t *testing.T) {
	_, _, reset := ExtractRateLimitHeaders(map[string][]string{"x-ratelimit-reset": {"abc"}})
	if reset != 0 {
		t.Fatalf("expected reset 0 for non-numeric value, got %d", reset)
	}
}
