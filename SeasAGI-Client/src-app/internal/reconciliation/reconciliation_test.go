package reconciliation

import (
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

func TestParseCSVAutoDetect(t *testing.T) {
	csvText := `date,model,prompt_tokens,completion_tokens,total_cost
2026-12-01,gpt-4o-2024-08-06,1000,500,0.02
2026-12-02,gpt-4o-mini,2000,1000,0.003
`
	rows, err := ParseCSV(csvText, ColumnMapping{})
	if err != nil {
		t.Fatalf("ParseCSV: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0].Date != "2026-12-01" || rows[0].InputTokens != 1000 || rows[0].OutputTokens != 500 {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[0].AmountMicro != 20000 {
		t.Fatalf("expected 20000 micro, got %d", rows[0].AmountMicro)
	}
	if rows[1].Currency != "USD" {
		t.Fatalf("expected default USD, got %q", rows[1].Currency)
	}
}

func TestParseCSVChineseHeaders(t *testing.T) {
	csvText := `日期,模型,输入tokens,输出tokens,金额
2026/12/03,claude-sonnet-4-20250514,300,200,$0.004
`
	rows, err := ParseCSV(csvText, ColumnMapping{})
	if err != nil {
		t.Fatalf("ParseCSV: %v", err)
	}
	if rows[0].Date != "2026-12-03" {
		t.Fatalf("expected normalized date, got %q", rows[0].Date)
	}
	if rows[0].AmountMicro != 4000 {
		t.Fatalf("expected 4000 micro, got %d", rows[0].AmountMicro)
	}
}

func TestParseCSVMissingColumn(t *testing.T) {
	if _, err := ParseCSV("date,foo\n2026-12-01,x\n", ColumnMapping{}); err == nil {
		t.Fatal("expected missing model/amount error")
	}
}

func TestParseCSVUnsupportedCurrency(t *testing.T) {
	csvText := "date,model,amount,currency\n2026-12-01,gpt-4o,1.0,CNY\n"
	if _, err := ParseCSV(csvText, ColumnMapping{}); err == nil {
		t.Fatal("expected unsupported currency error")
	}
}

func TestParseCSVBadDate(t *testing.T) {
	csvText := "date,model,amount\nnot-a-date,gpt-4o,1.0\n"
	if _, err := ParseCSV(csvText, ColumnMapping{}); err == nil {
		t.Fatal("expected bad date error")
	}
}

// localRecords builds local usage records, convenient for covering the four result types.
func localRecords(rows ...usage.UsageRecord) []usage.UsageRecord {
	return rows
}

func localRecord(date, model string, input, output, costMicro int64, status string) usage.UsageRecord {
	return usage.UsageRecord{
		Timestamp:     date + "T12:00:00Z",
		Model:         model,
		InputTokens:   input,
		OutputTokens:  output,
		CostMicro:     costMicro,
		PricingStatus: status,
	}
}

func TestReconcileFourStatuses(t *testing.T) {
	bills := []BillRow{
		{Date: "2026-12-01", Model: "gpt-4o", InputTokens: 100, OutputTokens: 50, AmountMicro: 900},
		{Date: "2026-12-02", Model: "gpt-4o", InputTokens: 100, OutputTokens: 50, AmountMicro: 500},
		{Date: "2026-12-04", Model: "provider-only", InputTokens: 1, OutputTokens: 1, AmountMicro: 700},
		{Date: "2026-12-05", Model: "gpt-4o", InputTokens: 10, OutputTokens: 5, AmountMicro: 300},
	}
	records := localRecords(
		// 12-01 amount matches -> matched
		localRecord("2026-12-01", "gpt-4o", 100, 50, 900, usage.PricingStatusPriced),
		// 12-02 amount differs by 500 -> amount_mismatch
		localRecord("2026-12-02", "gpt-4o", 100, 50, 1000, usage.PricingStatusPriced),
		// 12-03 only local -> local_only
		localRecord("2026-12-03", "gpt-4o", 10, 10, 200, usage.PricingStatusPriced),
		// 12-05 amount matches -> matched
		localRecord("2026-12-05", "gpt-4o", 10, 5, 300, usage.PricingStatusPriced),
	)

	report := Reconcile(bills, records, Rule{AmountToleranceMicro: 0})
	if report.Summary.Matched != 2 {
		t.Fatalf("expected 2 matched, got %+v", report.Summary)
	}
	if report.Summary.AmountMismatch != 1 || report.Summary.ProviderOnly != 1 || report.Summary.LocalOnly != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	if report.DiffMicro != report.LocalCostMicro-report.BillCostMicro {
		t.Fatalf("diff mismatch: %+v", report)
	}
}

func TestReconcileToleranceBoundaries(t *testing.T) {
	bills := []BillRow{{Date: "2026-12-01", Model: "m", AmountMicro: 1000}}
	records := localRecords(localRecord("2026-12-01", "m", 0, 0, 1005, usage.PricingStatusPriced))

	// Amount tolerance covers a 5 micro difference.
	report := Reconcile(bills, records, Rule{AmountToleranceMicro: 5})
	if report.Summary.Matched != 1 {
		t.Fatalf("expected matched within amount tolerance, got %+v", report.Summary)
	}
	// Insufficient tolerance and no ratio tolerance -> amount mismatch.
	report = Reconcile(bills, records, Rule{AmountToleranceMicro: 4})
	if report.Summary.AmountMismatch != 1 {
		t.Fatalf("expected amount mismatch, got %+v", report.Summary)
	}
	// Ratio tolerance covers it: 0.5% >= 5/1000.
	report = Reconcile(bills, records, Rule{RatioTolerance: 0.005})
	if report.Summary.Matched != 1 {
		t.Fatalf("expected matched within ratio tolerance, got %+v", report.Summary)
	}
}

func TestReconcileUnpricedNeverMatched(t *testing.T) {
	bills := []BillRow{{Date: "2026-12-01", Model: "m", AmountMicro: 1000}}
	for _, status := range []string{
		usage.PricingStatusFallback, usage.PricingStatusSkipped, usage.PricingStatusUnpriced,
	} {
		records := localRecords(localRecord("2026-12-01", "m", 0, 0, 1000, status))
		report := Reconcile(bills, records, Rule{AmountToleranceMicro: 100})
		if report.Summary.AmountMismatch != 1 || report.Entries[0].Note != "local_cost_unpriced" {
			t.Fatalf("status %q must not match: %+v", status, report)
		}
	}
}

func TestReconcileCanonicalModelMerges(t *testing.T) {
	bills := []BillRow{{Date: "2026-12-01", Model: "gpt-4o-2024-08-06", InputTokens: 10, AmountMicro: 500}}
	records := localRecords(localRecord("2026-12-01", "gpt-4o", 10, 0, 500, usage.PricingStatusPriced))
	report := Reconcile(bills, records, Rule{})
	if report.Summary.Matched != 1 {
		t.Fatalf("expected canonical model merge to match, got %+v", report)
	}
	if report.Entries[0].Model != "gpt-4o" {
		t.Fatalf("expected canonical model, got %q", report.Entries[0].Model)
	}
}

func TestReconcileDateRangeFilter(t *testing.T) {
	bills := []BillRow{{Date: "2026-12-01", Model: "m", AmountMicro: 100}}
	records := localRecords(localRecord("2026-12-10", "m", 0, 0, 100, usage.PricingStatusPriced))
	report := Reconcile(bills, records, Rule{DateFrom: "2026-12-01", DateTo: "2026-12-05"})
	if report.Summary.ProviderOnly != 1 || report.Summary.LocalOnly != 0 {
		t.Fatalf("date range must exclude local-only record: %+v", report.Summary)
	}
}

func TestExportCSV(t *testing.T) {
	report := Reconcile(
		[]BillRow{{Date: "2026-12-01", Model: "m", AmountMicro: 100}},
		localRecords(localRecord("2026-12-01", "m", 1, 1, 100, usage.PricingStatusPriced)),
		Rule{},
	)
	out, err := ExportCSV(report)
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if !strings.HasPrefix(out, "date,model,status,") {
		t.Fatalf("missing header: %s", out)
	}
	if !strings.Contains(out, "matched") {
		t.Fatalf("missing matched row: %s", out)
	}
}
