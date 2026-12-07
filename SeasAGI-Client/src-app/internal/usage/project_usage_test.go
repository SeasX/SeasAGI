package usage

import "testing"

func TestProjectUsageAggregation(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{ChannelID: "ch", Model: "gpt-4o", InputTokens: 1000, OutputTokens: 500, ProjectID: "p1", CostCenter: "cc1"})
	svc.RecordUsageV2(UsageDetail{ChannelID: "ch", Model: "gpt-4o", InputTokens: 1000, OutputTokens: 500, ProjectID: "p1", CostCenter: "cc1"})
	svc.RecordUsageV2(UsageDetail{ChannelID: "ch", Model: "gpt-4o-mini", InputTokens: 100, OutputTokens: 100, ProjectID: "p2"})
	svc.RecordUsageV2(UsageDetail{ChannelID: "ch", Model: "gpt-4o-mini", InputTokens: 100, OutputTokens: 100})

	rows := svc.GetProjectUsage()
	if len(rows) != 3 {
		t.Fatalf("expected 3 buckets, got %d: %+v", len(rows), rows)
	}
	// By cost descending: p1's two gpt-4o calls have the highest cost.
	if rows[0].ProjectID != "p1" || rows[0].CostCenter != "cc1" {
		t.Fatalf("unexpected first bucket: %+v", rows[0])
	}
	if rows[0].Requests != 2 || rows[0].CostMicro != 15000 {
		t.Fatalf("unexpected p1 aggregate: %+v", rows[0])
	}
	if rows[0].CostUSD != MicroToUSD(rows[0].CostMicro) {
		t.Fatalf("cost usd mismatch: %+v", rows[0])
	}
	// Unattributed records keep an empty key.
	foundEmpty := false
	for _, row := range rows {
		if row.ProjectID == "" && row.CostCenter == "" {
			foundEmpty = true
		}
	}
	if !foundEmpty {
		t.Fatalf("unattributed bucket missing: %+v", rows)
	}
}

func TestUsageRecordCarriesAttribution(t *testing.T) {
	svc := newTestService(t)
	svc.RecordUsageV2(UsageDetail{ChannelID: "ch", Model: "gpt-4o", InputTokens: 10, OutputTokens: 5, ProjectID: "proj", CostCenter: "cc"})

	rec := lastRecord(t, svc)
	if rec.ProjectID != "proj" || rec.CostCenter != "cc" {
		t.Fatalf("attribution not recorded: %+v", rec)
	}
}
