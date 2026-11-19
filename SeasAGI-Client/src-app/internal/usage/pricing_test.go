package usage

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
)

func TestUSDPricingConversion(t *testing.T) {
	p := USDPricing("gpt-4o", 2.5, 10)
	if p.InputMicroPer1M != 2_500_000 {
		t.Fatalf("expected input 2500000 micro/1M, got %d", p.InputMicroPer1M)
	}
	if p.OutputMicroPer1M != 10_000_000 {
		t.Fatalf("expected output 10000000 micro/1M, got %d", p.OutputMicroPer1M)
	}
	if got := p.InputPriceUSDPer1M(); got != 2.5 {
		t.Fatalf("expected input USD 2.5, got %v", got)
	}
}

// Legacy persistence files only have USD unit prices; after loading they must be
// converted to micro units, not read as 0.
func TestModelPricingUnmarshalLegacyFormat(t *testing.T) {
	var p ModelPricing
	if err := json.Unmarshal([]byte(`{"model":"gpt-4o","input_price_per_1m":2.5,"output_price_per_1m":10}`), &p); err != nil {
		t.Fatalf("unmarshal legacy pricing failed: %v", err)
	}
	if p.InputMicroPer1M != 2_500_000 || p.OutputMicroPer1M != 10_000_000 {
		t.Fatalf("legacy pricing converted incorrectly: %+v", p)
	}
}

// When both new and old fields are present, the micro units win to avoid double conversion.
func TestModelPricingUnmarshalPrefersMicro(t *testing.T) {
	var p ModelPricing
	raw := `{"model":"m","input_price_per_1m":99,"input_micro_per_1m":123456}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("unmarshal pricing failed: %v", err)
	}
	if p.InputMicroPer1M != 123456 {
		t.Fatalf("expected micro field to win, got %d", p.InputMicroPer1M)
	}
}

// Fixed pricing snapshot + fixed usage: the per-request cost must be fully
// deterministic, independent of float accumulation.
func TestEstimateCostMicro_FixedSnapshot(t *testing.T) {
	p := ModelPricing{
		Model:                  "snapshot-model",
		InputMicroPer1M:        2_500_000,
		OutputMicroPer1M:       10_000_000,
		CacheReadMicroPer1M:    250_000,
		CacheWrite5mMicroPer1M: 3_125_000,
		CacheWrite1hMicroPer1M: 6_250_000,
	}
	detail := UsageDetail{
		UncachedInputTokens: 1_000_000,
		CacheReadTokens:     1_000_000,
		CacheWrite5mTokens:  1_000_000,
		CacheWrite1hTokens:  1_000_000,
		CacheWriteTokens:    2_000_000,
		NonReasoningOutput:  1_000_000,
		ReasoningTokens:     1_000_000,
		UnclassifiedTokens:  1_000_000,
	}
	// 2.5 + 0.25 + 3.125 + 6.25 + 10 + 10 + 2.5 = 34.625 USD
	const want int64 = 34_625_000
	if got := estimateCostMicro(detail, p); got != want {
		t.Fatalf("expected %d micro, got %d", want, got)
	}
}

// When no TTL split is provided, cache writes are priced at the 5-minute rate
// (default premium 1.25x).
func TestEstimateCostMicro_CacheWriteFallsBackTo5m(t *testing.T) {
	p := USDPricing("m", 2.5, 10)
	detail := UsageDetail{CacheWriteTokens: 1_000_000}
	want := int64(math.Round(2.5 * 1.25 * MicroPerUSD))
	if got := estimateCostMicro(detail, p); got != want {
		t.Fatalf("expected %d micro, got %d", want, got)
	}
}

func TestEstimateCostMicro_RequestFixedFee(t *testing.T) {
	p := ModelPricing{Model: "m", RequestFixedMicro: 1234}
	if got := estimateCostMicro(UsageDetail{}, p); got != 1234 {
		t.Fatalf("expected fixed fee 1234, got %d", got)
	}
}

func TestRecordUsageV2_MicroIsAuthoritative(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{Model: "gpt-4o", InputTokens: 1_000_000, OutputTokens: 500_000})
	records := svc.GetAllRecords()
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].CostMicro != 7_500_000 {
		t.Fatalf("expected 7500000 micro, got %d", records[0].CostMicro)
	}
	if records[0].CostUSD != 7.5 {
		t.Fatalf("expected USD 7.5, got %v", records[0].CostUSD)
	}
}

func TestRecordUsageV2_UnknownModelRejectPolicy(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetUnknownModelPolicy(UnknownModelReject); err != nil {
		t.Fatalf("SetUnknownModelPolicy failed: %v", err)
	}
	svc.RecordUsage("ch1", "Channel 1", "unknown-model", 1_000_000, 500_000)
	records := svc.GetAllRecords()
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	r := records[0]
	if !r.CostEstimated || !r.BillingSkipped {
		t.Fatalf("expected estimated+skipped flags, got %+v", r)
	}
	if r.CostMicro != 0 || r.CostUSD != 0 {
		t.Fatalf("expected zero cost under reject policy, got micro=%d usd=%v", r.CostMicro, r.CostUSD)
	}
}

func TestUnknownModelPolicyPersistsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	svc.initDefaultPricing()
	if err := svc.SetUnknownModelPolicy(UnknownModelReject); err != nil {
		t.Fatalf("SetUnknownModelPolicy failed: %v", err)
	}

	reloaded := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	reloaded.load()
	if got := reloaded.UnknownModelPolicy(); got != UnknownModelReject {
		t.Fatalf("expected reject policy after reload, got %q", got)
	}
}

func TestSetUnknownModelPolicy_RejectsInvalidValue(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetUnknownModelPolicy("bogus"); err == nil {
		t.Fatal("expected error for invalid policy")
	}
	if got := svc.UnknownModelPolicy(); got != UnknownModelFallback {
		t.Fatalf("policy must stay fallback, got %q", got)
	}
}
