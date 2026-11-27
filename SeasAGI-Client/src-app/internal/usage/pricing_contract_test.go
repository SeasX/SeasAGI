package usage

import (
	"testing"
	"time"
)

// TestPricingStatus_KnownModel verifies that a known model is priced and no
// tokens are flagged as unpriced.
func TestPricingStatus_KnownModel(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "gpt-4o", 1000, 500)

	recs := svc.GetAllRecords()
	if len(recs) != 1 {
		t.Fatalf("expected 1 record, got %d", len(recs))
	}
	r := recs[0]
	if r.PricingStatus != PricingStatusPriced {
		t.Errorf("expected pricing_status %q, got %q", PricingStatusPriced, r.PricingStatus)
	}
	if r.UnpricedTokens != 0 {
		t.Errorf("expected no unpriced tokens, got %d", r.UnpricedTokens)
	}
	if r.CacheUnknownTokens != 0 {
		t.Errorf("expected no cache-unknown tokens, got %d", r.CacheUnknownTokens)
	}
}

// TestPricingStatus_UnknownModelFallback verifies fallback billing keeps the
// unknown tokens auditable instead of silently pricing them as zero.
func TestPricingStatus_UnknownModelFallback(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "totally-unknown-model", 1000, 500)

	r := svc.GetAllRecords()[0]
	if r.PricingStatus != PricingStatusFallback {
		t.Errorf("expected pricing_status %q, got %q", PricingStatusFallback, r.PricingStatus)
	}
	if !r.CostEstimated {
		t.Error("expected cost_estimated to be true for fallback pricing")
	}
	if r.UnpricedTokens != 1500 {
		t.Errorf("expected 1500 unpriced tokens, got %d", r.UnpricedTokens)
	}
}

// TestPricingStatus_UnknownModelReject verifies the reject policy records zero
// cost but still flags the unpriced tokens.
func TestPricingStatus_UnknownModelReject(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetUnknownModelPolicy(UnknownModelReject); err != nil {
		t.Fatalf("set policy: %v", err)
	}
	svc.RecordUsage("ch1", "Channel 1", "totally-unknown-model", 1000, 500)

	r := svc.GetAllRecords()[0]
	if r.PricingStatus != PricingStatusSkipped {
		t.Errorf("expected pricing_status %q, got %q", PricingStatusSkipped, r.PricingStatus)
	}
	if !r.BillingSkipped {
		t.Error("expected billing_skipped true under reject policy")
	}
	if r.CostMicro != 0 {
		t.Errorf("expected zero cost under reject policy, got %d", r.CostMicro)
	}
	if r.UnpricedTokens != 1500 {
		t.Errorf("expected 1500 unpriced tokens, got %d", r.UnpricedTokens)
	}
}

// TestCacheUnknownTokens verifies cache tokens billed at a ratio-derived price
// are counted when the model has no explicit cache price.
func TestCacheUnknownTokens(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{
		ChannelID:        "ch1",
		ChannelName:      "Channel 1",
		Model:            "gpt-4o",
		CacheReadTokens:  120,
		CacheWriteTokens: 80,
	})

	r := svc.GetAllRecords()[0]
	if r.CacheUnknownTokens != 200 {
		t.Errorf("expected 200 cache-unknown tokens, got %d", r.CacheUnknownTokens)
	}
}

// TestGetHourlyUsage verifies hourly bucketing aggregates the current hour and
// returns a continuous series ending at the current UTC hour.
func TestGetHourlyUsage(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "gpt-4o", 1000, 500)

	buckets := svc.GetHourlyUsage(3)
	if len(buckets) != 3 {
		t.Fatalf("expected 3 buckets, got %d", len(buckets))
	}
	last := buckets[len(buckets)-1]
	wantHour := time.Now().UTC().Truncate(time.Hour).Format(time.RFC3339)
	if last.Hour != wantHour {
		t.Errorf("expected last bucket %q, got %q", wantHour, last.Hour)
	}
	if last.TotalRequests != 1 {
		t.Errorf("expected 1 request in current hour, got %d", last.TotalRequests)
	}
	if last.TotalInputTokens != 1000 || last.TotalOutputTokens != 500 {
		t.Errorf("unexpected token totals: in=%d out=%d", last.TotalInputTokens, last.TotalOutputTokens)
	}
}
