package usage

import "testing"

// TestLookupPricing_ListPrices locks the generated table to the providers'
// official list prices (USD per 1M tokens), verified 2026-12-07. The table is
// generated from pricing/model-prices.yaml; if this test fails after a
// regeneration, the master file was edited away from list price - fix the
// master, not this test, unless the provider actually changed the price.
func TestLookupPricing_ListPrices(t *testing.T) {
	cases := []struct {
		model       string
		inputMicro  int64
		outputMicro int64
	}{
		{"gpt-5", 1_250_000, 10_000_000},
		{"gpt-5-mini", 250_000, 2_000_000},
		{"gpt-5-nano", 50_000, 400_000},
		{"gpt-5.5", 5_000_000, 30_000_000},
		{"gpt-5.4-mini", 750_000, 4_500_000},
		{"claude-4-sonnet", 3_000_000, 15_000_000},
		{"claude-4-opus", 15_000_000, 75_000_000},
		{"claude-opus-4-6", 5_000_000, 25_000_000},
		{"gemini-2.5-flash", 300_000, 2_500_000},
		{"gpt-4o", 2_500_000, 10_000_000},
		{"deepseek-chat", 270_000, 1_100_000},
	}
	for _, c := range cases {
		p, ok := LookupPricing(c.model)
		if !ok {
			t.Errorf("%s: no pricing entry", c.model)
			continue
		}
		if p.InputMicroPer1M != c.inputMicro || p.OutputMicroPer1M != c.outputMicro {
			t.Errorf("%s: got %d/%d micro per 1M, want %d/%d",
				c.model, p.InputMicroPer1M, p.OutputMicroPer1M, c.inputMicro, c.outputMicro)
		}
	}
}

// TestLookupPricing_PrefixMatch guards the longest-prefix rule against the
// regression class fixed alongside the master table: a dated or suffixed id
// must resolve to the most specific row, never to a shorter family row.
func TestLookupPricing_PrefixMatch(t *testing.T) {
	p, ok := LookupPricing("gpt-5-mini-2025-08-07")
	if !ok || p.Model != "gpt-5-mini" {
		t.Fatalf("gpt-5-mini-2025-08-07 resolved to %q (ok=%v), want gpt-5-mini", p.Model, ok)
	}
	p, ok = LookupPricing("gpt-5-2025-08-07")
	if !ok || p.Model != "gpt-5" {
		t.Fatalf("gpt-5-2025-08-07 resolved to %q (ok=%v), want gpt-5", p.Model, ok)
	}
}
