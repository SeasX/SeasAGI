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
