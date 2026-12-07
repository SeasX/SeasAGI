// Package reconciliation implements reconciliation between local usage and provider bills (P0-1).
//
// BYOK users' provider bills usually provide only "date / model / tokens / amount",
// without a local request id, so the client aggregates by "date + normalized model" and then compares amount and tokens,
// outputting four kinds of differences: matched / provider_only / local_only / amount_mismatch.
package reconciliation

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// Reconciliation result statuses (consistent with the platform-side semantics).
const (
	StatusMatched        = "matched"
	StatusProviderOnly   = "provider_only"
	StatusLocalOnly      = "local_only"
	StatusAmountMismatch = "amount_mismatch"
)

// MicroPerUSD is the number of micro-USD corresponding to 1 USD.
const MicroPerUSD = 1_000_000

// BillRow is a row in a provider bill (already parsed into unified units).
type BillRow struct {
	Date         string `json:"date"` // YYYY-MM-DD
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	AmountMicro  int64  `json:"amount_micro"`
	Currency     string `json:"currency"`
	RequestID    string `json:"request_id,omitempty"`
	Provider     string `json:"provider,omitempty"`
}

// ColumnMapping explicitly specifies CSV column names; when empty, they are auto-detected from common aliases.
type ColumnMapping struct {
	Date         string `json:"date"`
	Model        string `json:"model"`
	InputTokens  string `json:"input_tokens"`
	OutputTokens string `json:"output_tokens"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	RequestID    string `json:"request_id"`
	Provider     string `json:"provider"`
}

// Rule defines the reconciliation tolerance; a match is considered if either the amount tolerance or the ratio tolerance is satisfied.
type Rule struct {
	AmountToleranceMicro int64   `json:"amount_tolerance_micro"`
	RatioTolerance       float64 `json:"ratio_tolerance"` // 0.01 = 1%
	DateFrom             string  `json:"date_from,omitempty"`
	DateTo               string  `json:"date_to,omitempty"`
}

// Entry is one reconciliation discrepancy detail.
type Entry struct {
	Date              string `json:"date"`
	Model             string `json:"model"`
	Status            string `json:"status"`
	BillInputTokens   int64  `json:"bill_input_tokens"`
	BillOutputTokens  int64  `json:"bill_output_tokens"`
	LocalInputTokens  int64  `json:"local_input_tokens"`
	LocalOutputTokens int64  `json:"local_output_tokens"`
	BillCostMicro     int64  `json:"bill_cost_micro"`
	LocalCostMicro    int64  `json:"local_cost_micro"`
	DiffMicro         int64  `json:"diff_micro"`
	Note              string `json:"note,omitempty"`
}

// Summary is the count of the four kinds of differences.
type Summary struct {
	Matched        int `json:"matched"`
	ProviderOnly   int `json:"provider_only"`
	LocalOnly      int `json:"local_only"`
	AmountMismatch int `json:"amount_mismatch"`
}

// Report is the complete result of one reconciliation run.
type Report struct {
	GeneratedAt    string   `json:"generated_at"`
	Rule           Rule     `json:"rule"`
	Summary        Summary  `json:"summary"`
	Entries        []Entry  `json:"entries"`
	BillCostMicro  int64    `json:"bill_cost_micro"`
	LocalCostMicro int64    `json:"local_cost_micro"`
	DiffMicro      int64    `json:"diff_micro"`
	Warnings       []string `json:"warnings,omitempty"`
}

// headerAliases defines common bill header aliases; matching lowercases and strips spaces/underscores.
var headerAliases = map[string][]string{
	"date":     {"date", "day", "usagedate", "billingdate", "日期", "时间", "timestamp"},
	"model":    {"model", "modelname", "模型"},
	"input":    {"inputtokens", "prompttokens", "input", "prompt", "输入tokens", "输入"},
	"output":   {"outputtokens", "completiontokens", "output", "completion", "输出tokens", "输出"},
	"amount":   {"amount", "cost", "totalcost", "totalcostusd", "amountusd", "金额", "费用", "成本"},
	"currency": {"currency", "币种"},
	"request":  {"requestid", "id", "请求id"},
	"provider": {"provider", "vendor", "供应商"},
}

// ParseCSV parses a generic provider bill CSV. Columns are auto-detected when mapping fields are empty.
func ParseCSV(data string, mapping ColumnMapping) ([]BillRow, error) {
	data = strings.TrimPrefix(data, "\ufeff")
	reader := csv.NewReader(strings.NewReader(data))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse csv: %w", err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("csv needs a header and at least one data row")
	}
	index, err := resolveMapping(records[0], mapping)
	if err != nil {
		return nil, err
	}
	rows := make([]BillRow, 0, len(records)-1)
	for line, record := range records[1:] {
		row, rowErr := parseRow(record, index)
		if rowErr != nil {
			return nil, fmt.Errorf("line %d: %w", line+2, rowErr)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// columnIndex records the position of each logical column in the CSV; -1 means it is absent.
type columnIndex struct {
	date, model, input, output, amount, currency, request, provider int
}

func resolveMapping(header []string, mapping ColumnMapping) (columnIndex, error) {
	normalized := make([]string, len(header))
	for i, h := range header {
		normalized[i] = normalizeHeader(h)
	}
	explicit := map[string]string{
		"date": mapping.Date, "model": mapping.Model, "input": mapping.InputTokens,
		"output": mapping.OutputTokens, "amount": mapping.Amount, "currency": mapping.Currency,
		"request": mapping.RequestID, "provider": mapping.Provider,
	}
	find := func(field string) int {
		if name := normalizeHeader(explicit[field]); name != "" {
			for i, h := range normalized {
				if h == name {
					return i
				}
			}
			return -1
		}
		aliases := headerAliases[field]
		for i, h := range normalized {
			for _, alias := range aliases {
				if h == alias {
					return i
				}
			}
		}
		return -1
	}
	idx := columnIndex{
		date: find("date"), model: find("model"), input: find("input"), output: find("output"),
		amount: find("amount"), currency: find("currency"), request: find("request"), provider: find("provider"),
	}
	if idx.date < 0 {
		return idx, fmt.Errorf("missing date column (aliases: %s)", strings.Join(headerAliases["date"], ", "))
	}
	if idx.model < 0 {
		return idx, fmt.Errorf("missing model column (aliases: %s)", strings.Join(headerAliases["model"], ", "))
	}
	if idx.amount < 0 {
		return idx, fmt.Errorf("missing amount column (aliases: %s)", strings.Join(headerAliases["amount"], ", "))
	}
	return idx, nil
}

func normalizeHeader(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.ReplaceAll(h, "_", "")
	h = strings.ReplaceAll(h, " ", "")
	h = strings.ReplaceAll(h, "-", "")
	return h
}

func parseRow(record []string, idx columnIndex) (BillRow, error) {
	cell := func(i int) string {
		if i < 0 || i >= len(record) {
			return ""
		}
		return strings.TrimSpace(record[i])
	}
	date, err := normalizeDate(cell(idx.date))
	if err != nil {
		return BillRow{}, err
	}
	model := cell(idx.model)
	if model == "" {
		return BillRow{}, fmt.Errorf("empty model")
	}
	input, err := parseCount(cell(idx.input))
	if err != nil {
		return BillRow{}, fmt.Errorf("input tokens: %w", err)
	}
	output, err := parseCount(cell(idx.output))
	if err != nil {
		return BillRow{}, fmt.Errorf("output tokens: %w", err)
	}
	amount, err := parseAmountMicro(cell(idx.amount))
	if err != nil {
		return BillRow{}, err
	}
	currency := strings.ToUpper(cell(idx.currency))
	if currency == "" {
		currency = "USD"
	}
	if currency != "USD" {
		return BillRow{}, fmt.Errorf("unsupported currency %q (only USD is supported)", currency)
	}
	return BillRow{
		Date:         date,
		Model:        model,
		InputTokens:  input,
		OutputTokens: output,
		AmountMicro:  amount,
		Currency:     currency,
		RequestID:    cell(idx.request),
		Provider:     cell(idx.provider),
	}, nil
}

func normalizeDate(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("empty date")
	}
	layouts := []string{
		"2006-01-02", "2006/01/02", "2006.01.02",
		time.RFC3339, "2006-01-02 15:04:05", "2006/01/02 15:04:05",
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, value); err == nil {
			return ts.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("unrecognized date %q", value)
}

func parseCount(value string) (int64, error) {
	value = strings.ReplaceAll(value, ",", "")
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q", value)
	}
	if n < 0 {
		return 0, fmt.Errorf("negative number %q", value)
	}
	return n, nil
}

func parseAmountMicro(value string) (int64, error) {
	value = strings.ReplaceAll(value, "$", "")
	value = strings.ReplaceAll(value, ",", "")
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("empty amount")
	}
	usd, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount %q", value)
	}
	if usd < 0 {
		return 0, fmt.Errorf("negative amount %q", value)
	}
	return int64(math.Round(usd * MicroPerUSD)), nil
}

// aggregate is the aggregate value for a "date+model" key.
type aggregate struct {
	inputTokens  int64
	outputTokens int64
	costMicro    int64
	unpriced     bool
}

// Reconcile aggregates bills and local usage by "date + normalized model" and compares them.
func Reconcile(bills []BillRow, records []usage.UsageRecord, rule Rule) Report {
	billAgg := make(map[string]*aggregate, len(bills))
	for _, row := range bills {
		if !withinRange(row.Date, rule) {
			continue
		}
		key := row.Date + "|" + canonicalModel(row.Model)
		entry, ok := billAgg[key]
		if !ok {
			entry = &aggregate{}
			billAgg[key] = entry
		}
		entry.inputTokens += row.InputTokens
		entry.outputTokens += row.OutputTokens
		entry.costMicro += row.AmountMicro
	}

	localAgg := make(map[string]*aggregate)
	for _, rec := range records {
		ts, err := time.Parse(time.RFC3339, rec.Timestamp)
		if err != nil {
			continue
		}
		date := ts.Format("2006-01-02")
		if !withinRange(date, rule) {
			continue
		}
		key := date + "|" + canonicalModel(rec.Model)
		entry, ok := localAgg[key]
		if !ok {
			entry = &aggregate{}
			localAgg[key] = entry
		}
		entry.inputTokens += rec.InputTokens
		entry.outputTokens += rec.OutputTokens
		entry.costMicro += rec.CostMicro
		if recordUnpriced(rec) {
			entry.unpriced = true
		}
	}

	keys := make([]string, 0, len(billAgg)+len(localAgg))
	seen := make(map[string]struct{}, len(billAgg)+len(localAgg))
	for key := range billAgg {
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	for key := range localAgg {
		if _, ok := seen[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	report := Report{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Rule:        rule,
		Entries:     make([]Entry, 0, len(keys)),
	}
	for _, key := range keys {
		parts := strings.SplitN(key, "|", 2)
		entry := Entry{Date: parts[0], Model: parts[1]}
		bill := billAgg[key]
		local := localAgg[key]
		if bill != nil {
			entry.BillInputTokens = bill.inputTokens
			entry.BillOutputTokens = bill.outputTokens
			entry.BillCostMicro = bill.costMicro
		}
		if local != nil {
			entry.LocalInputTokens = local.inputTokens
			entry.LocalOutputTokens = local.outputTokens
			entry.LocalCostMicro = local.costMicro
		}
		entry.DiffMicro = entry.LocalCostMicro - entry.BillCostMicro
		switch {
		case bill == nil:
			entry.Status = StatusLocalOnly
		case local == nil:
			entry.Status = StatusProviderOnly
		case local.unpriced:
			entry.Status = StatusAmountMismatch
			entry.Note = "local_cost_unpriced"
		case withinTolerance(entry.BillCostMicro, entry.LocalCostMicro, rule):
			entry.Status = StatusMatched
			if entry.BillInputTokens != entry.LocalInputTokens || entry.BillOutputTokens != entry.LocalOutputTokens {
				entry.Note = "token_mismatch"
			}
		default:
			entry.Status = StatusAmountMismatch
		}
		report.Summary.add(entry.Status)
		report.BillCostMicro += entry.BillCostMicro
		report.LocalCostMicro += entry.LocalCostMicro
		report.Entries = append(report.Entries, entry)
	}
	report.DiffMicro = report.LocalCostMicro - report.BillCostMicro
	return report
}

func (s *Summary) add(status string) {
	switch status {
	case StatusMatched:
		s.Matched++
	case StatusProviderOnly:
		s.ProviderOnly++
	case StatusLocalOnly:
		s.LocalOnly++
	case StatusAmountMismatch:
		s.AmountMismatch++
	}
}

func withinRange(date string, rule Rule) bool {
	if rule.DateFrom != "" && date < rule.DateFrom {
		return false
	}
	if rule.DateTo != "" && date > rule.DateTo {
		return false
	}
	return true
}

func withinTolerance(bill, local int64, rule Rule) bool {
	diff := bill - local
	if diff < 0 {
		diff = -diff
	}
	if diff <= rule.AmountToleranceMicro {
		return true
	}
	if bill > 0 && rule.RatioTolerance > 0 {
		return float64(diff)/float64(bill) <= rule.RatioTolerance
	}
	return false
}

// recordUnpriced reports whether a local record is "without a trusted price" (missing price/refused).
// Legacy records without PricingStatus are not treated as missing price, avoiding judging all historical data as differences.
func recordUnpriced(rec usage.UsageRecord) bool {
	if rec.BillingSkipped {
		return true
	}
	switch rec.PricingStatus {
	case usage.PricingStatusFallback, usage.PricingStatusSkipped, usage.PricingStatusUnpriced:
		return true
	}
	return false
}

// canonicalModel normalizes model names with a date suffix, making alignment with bill models easier.
func canonicalModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	if pricing, ok := usage.LookupPricing(model); ok {
		return pricing.Model
	}
	return model
}

// ExportCSV exports the reconciliation details as CSV.
func ExportCSV(report Report) (string, error) {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	header := []string{
		"date", "model", "status", "bill_input_tokens", "bill_output_tokens",
		"local_input_tokens", "local_output_tokens", "bill_cost_micro", "local_cost_micro", "diff_micro", "note",
	}
	if err := writer.Write(header); err != nil {
		return "", err
	}
	for _, entry := range report.Entries {
		row := []string{
			entry.Date, entry.Model, entry.Status,
			strconv.FormatInt(entry.BillInputTokens, 10), strconv.FormatInt(entry.BillOutputTokens, 10),
			strconv.FormatInt(entry.LocalInputTokens, 10), strconv.FormatInt(entry.LocalOutputTokens, 10),
			strconv.FormatInt(entry.BillCostMicro, 10), strconv.FormatInt(entry.LocalCostMicro, 10),
			strconv.FormatInt(entry.DiffMicro, 10), entry.Note,
		}
		if err := writer.Write(row); err != nil {
			return "", err
		}
	}
	writer.Flush()
	return buf.String(), writer.Error()
}
