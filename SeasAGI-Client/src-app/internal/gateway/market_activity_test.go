package gateway

import "testing"

func TestMarketActivityAccumulatesAndDrains(t *testing.T) {
	_ = DrainMarketActivity()
	recordMarketActivity("buyer", "g1", "m1", 100, 20)
	recordMarketActivity("buyer", "g1", "m1", 50, 10)
	recordMarketActivity("seller", "g1", "m1", 150, 30)
	recordMarketActivity("buyer", "", "m1", 1, 1) // no grant: ignored
	entries := DrainMarketActivity()
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	for _, e := range entries {
		wantReq := int64(2)
		if e.Role == "seller" {
			wantReq = 1
		}
		if e.Requests != wantReq || e.InputTokens != 150 || e.OutputTokens != 30 {
			t.Fatalf("bad aggregate: %+v", e)
		}
	}
	if got := DrainMarketActivity(); len(got) != 0 {
		t.Fatalf("drain must clear, got %d", len(got))
	}
	RestoreMarketActivity(entries)
	if got := DrainMarketActivity(); len(got) != 2 {
		t.Fatalf("restore must bring entries back, got %d", len(got))
	}
}

// P0 reconciliation: failed calls must be counted per window so both
// sides can see error rates, and the count must survive a
// restore/retry merge like the other counters.
func TestMarketActivityErrorCounting(t *testing.T) {
	_ = DrainMarketActivity()
	recordMarketActivityResult("buyer", "g1", "m1", 10, 5, false)
	recordMarketActivityResult("buyer", "g1", "m1", 0, 0, true)
	recordMarketActivityResult("seller", "g1", "m1", 3, 2, true)
	entries := DrainMarketActivity()
	byRole := map[string]MarketActivityEntry{}
	for _, e := range entries {
		byRole[e.Role] = e
	}
	buyer, ok := byRole["buyer"]
	if !ok || buyer.Requests != 2 || buyer.Errors != 1 {
		t.Fatalf("buyer entry = %+v, want requests=2 errors=1", buyer)
	}
	seller, ok := byRole["seller"]
	if !ok || seller.Requests != 1 || seller.Errors != 1 {
		t.Fatalf("seller entry = %+v, want requests=1 errors=1", seller)
	}

	RestoreMarketActivity(entries)
	recordMarketActivityResult("buyer", "g1", "m1", 0, 0, true)
	merged := DrainMarketActivity()
	for _, e := range merged {
		if e.Role == "buyer" && (e.Requests != 3 || e.Errors != 2) {
			t.Fatalf("merged buyer entry = %+v, want requests=3 errors=2", e)
		}
	}
}

func TestExtractUsageShapes(t *testing.T) {
	in, out := extractUsage([]byte(`{"usage":{"prompt_tokens":11,"completion_tokens":7},"choices":[]}`))
	if in != 11 || out != 7 {
		t.Fatalf("openai usage: %d/%d", in, out)
	}
	in, out = extractUsage([]byte(`{"usage":{"input_tokens":13,"output_tokens":5}}`))
	if in != 13 || out != 5 {
		t.Fatalf("anthropic usage: %d/%d", in, out)
	}
	sse := []byte("data: {\"choices\":[]}\n\ndata: {\"usage\":{\"prompt_tokens\":21,\"completion_tokens\":9}}\n\ndata: [DONE]\n\n")
	in, out = extractUsage(sse)
	if in != 21 || out != 9 {
		t.Fatalf("sse usage: %d/%d", in, out)
	}
	in, out = extractUsage([]byte(`{"choices":[]}`))
	if in != 0 || out != 0 {
		t.Fatalf("no usage: %d/%d", in, out)
	}
}
