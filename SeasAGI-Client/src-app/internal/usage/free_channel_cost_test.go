package usage

import "testing"

// R2-11 (2026-12-18): traffic served by a free channel records at
// zero local cost (tokens still counted), so it cannot trip the
// local monthly cost hard limit or per-key quota deductions.
func TestR2FreeChannelRecordsZeroCost(t *testing.T) {
	svc := newTestService(t)

	paid := svc.RecordUsageV2(UsageDetail{
		ChannelID: "ch-paid", Model: "gpt-4o", InputTokens: 1000, OutputTokens: 1000,
	})
	if paid <= 0 {
		t.Fatalf("paid channel cost = %v, want > 0 (control case)", paid)
	}

	free := svc.RecordUsageV2(UsageDetail{
		ChannelID: "ch-free", Model: "gpt-4o", InputTokens: 1000, OutputTokens: 1000,
		FreeChannel: true,
	})
	if free != 0 {
		t.Fatalf("free channel cost = %v, want 0", free)
	}

	recs := svc.GetAllRecords()
	if len(recs) != 2 {
		t.Fatalf("records = %d, want 2", len(recs))
	}
	var freeRec *UsageRecord
	for i := range recs {
		if recs[i].ChannelID == "ch-free" {
			freeRec = &recs[i]
		}
	}
	if freeRec == nil {
		t.Fatal("free record not found")
	}
	if freeRec.CostMicro != 0 || freeRec.CostUSD != 0 {
		t.Fatalf("free record cost = %d micro / %v usd, want 0", freeRec.CostMicro, freeRec.CostUSD)
	}
	if freeRec.PricingStatus != PricingStatusFree {
		t.Fatalf("free record pricing status = %q, want %q", freeRec.PricingStatus, PricingStatusFree)
	}
	if freeRec.InputTokens != 1000 || freeRec.OutputTokens != 1000 {
		t.Fatalf("free record tokens = %d/%d, want 1000/1000 (tokens still recorded)",
			freeRec.InputTokens, freeRec.OutputTokens)
	}
	if freeRec.UnpricedTokens != 0 {
		t.Fatalf("free record unpriced tokens = %d, want 0 (free is not unpriced)", freeRec.UnpricedTokens)
	}
}
