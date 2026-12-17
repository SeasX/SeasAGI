package main

import (
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
)

// TM-12 regression: the report idempotency key must be identical for
// a retry of the same window even after restored entries merged with
// newer activity (different counts) — otherwise the server inserts a
// duplicate row and the reconciliation report double-counts.
func TestMarketReportIDStableAcrossRetry(t *testing.T) {
	ws := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	first := gateway.MarketActivityEntry{Role: "buyer", GrantID: "g1", Model: "m1", Requests: 3, InputTokens: 10}
	merged := gateway.MarketActivityEntry{Role: "buyer", GrantID: "g1", Model: "m1", Requests: 9, InputTokens: 40, OutputTokens: 5}
	if a, b := marketReportID("dev_x", ws, first), marketReportID("dev_x", ws, merged); a != b {
		t.Fatalf("report ID changed across retry: %s vs %s", a, b)
	}
	other := gateway.MarketActivityEntry{Role: "seller", GrantID: "g1", Model: "m1", Requests: 3}
	if a, b := marketReportID("dev_x", ws, first), marketReportID("dev_x", ws, other); a == b {
		t.Fatal("report ID must differ across roles")
	}
	if a, b := marketReportID("dev_x", ws, first), marketReportID("dev_x", ws.Add(30*time.Second), first); a == b {
		t.Fatal("report ID must differ across windows")
	}
}
