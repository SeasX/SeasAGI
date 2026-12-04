package usage

import (
	"path/filepath"
	"strings"
	"testing"
)

func lastRecord(t *testing.T, svc *Service) UsageRecord {
	t.Helper()
	records := svc.GetAllRecords()
	if len(records) == 0 {
		t.Fatalf("expected at least one usage record")
	}
	return records[len(records)-1]
}

func TestPriceEvidencePriced(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "gpt-4o", 1000, 500)

	rec := lastRecord(t, svc)
	ev := rec.PriceEvidence
	if ev == nil {
		t.Fatalf("expected price evidence")
	}
	if ev.Source != PricingStatusPriced {
		t.Fatalf("source = %q, want priced", ev.Source)
	}
	if !strings.HasPrefix(ev.Version, pricingCatalogVersion+":") {
		t.Fatalf("unexpected version %q", ev.Version)
	}
	if ev.Price.InputMicroPer1M != USDToMicro(2.5) || ev.Price.OutputMicroPer1M != USDToMicro(10) {
		t.Fatalf("unexpected price snapshot: %+v", ev.Price)
	}
	if ev.CostMicro != rec.CostMicro || ev.CostMicro != 7500 {
		t.Fatalf("cost mismatch: evidence=%d record=%d", ev.CostMicro, rec.CostMicro)
	}
	if ev.ShadowPrice != nil {
		t.Fatalf("shadow price must be absent by default")
	}
}

func TestPriceEvidenceFallback(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "unknown-model", 100, 100)

	ev := lastRecord(t, svc).PriceEvidence
	if ev == nil || ev.Source != PricingStatusFallback {
		t.Fatalf("expected fallback evidence, got %+v", ev)
	}
	if ev.Price.InputMicroPer1M != USDToMicro(fallbackInputPricePer1M) {
		t.Fatalf("unexpected fallback price: %+v", ev.Price)
	}
}

func TestPriceEvidenceSkipped(t *testing.T) {
	svc := newTestService(t)
	if err := svc.SetUnknownModelPolicy(UnknownModelReject); err != nil {
		t.Fatalf("set policy: %v", err)
	}
	svc.RecordUsage("ch1", "Channel 1", "unknown-model", 100, 100)

	rec := lastRecord(t, svc)
	if rec.CostMicro != 0 || !rec.BillingSkipped {
		t.Fatalf("expected skipped billing, got %+v", rec)
	}
	if rec.PriceEvidence == nil || rec.PriceEvidence.Source != PricingStatusSkipped {
		t.Fatalf("expected skipped evidence, got %+v", rec.PriceEvidence)
	}
	if rec.PriceEvidence.CostMicro != 0 {
		t.Fatalf("skipped evidence cost must be 0, got %d", rec.PriceEvidence.CostMicro)
	}
}

func TestShadowPricingDoesNotAffectRecordedCost(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsage("ch1", "Channel 1", "gpt-4o", 1000, 500)
	baseCost := lastRecord(t, svc).CostMicro

	svc.SetShadowPricing([]ModelPricing{USDPricing("gpt-4o", 1, 1)})
	svc.RecordUsage("ch1", "Channel 1", "gpt-4o", 1000, 500)

	rec := lastRecord(t, svc)
	if rec.CostMicro != baseCost {
		t.Fatalf("shadow pricing must not change recorded cost: %d != %d", rec.CostMicro, baseCost)
	}
	ev := rec.PriceEvidence
	if ev == nil || ev.ShadowPrice == nil || ev.ShadowCostMicro == nil || ev.ShadowDeltaMicro == nil {
		t.Fatalf("expected shadow comparison in evidence: %+v", ev)
	}
	if *ev.ShadowCostMicro != 1500 {
		t.Fatalf("shadow cost = %d, want 1500", *ev.ShadowCostMicro)
	}
	if *ev.ShadowDeltaMicro != 1500-baseCost {
		t.Fatalf("shadow delta = %d, want %d", *ev.ShadowDeltaMicro, 1500-baseCost)
	}
}

func TestShadowPricingPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	svc := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	svc.initDefaultPricing()
	svc.SetShadowPricing([]ModelPricing{USDPricing("gpt-4o", 3, 12)})

	reloaded := &Service{records: make([]UsageRecord, 0), pricing: make([]ModelPricing, 0), path: path}
	reloaded.load()
	shadow := reloaded.GetShadowPricing()
	if len(shadow) != 1 || shadow[0].InputMicroPer1M != USDToMicro(3) {
		t.Fatalf("shadow pricing did not persist: %+v", shadow)
	}
}
