package usage

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestModelNameSegments(t *testing.T) {
	cases := map[string][]string{
		"claude-sonnet-4-5":                          {"claude", "sonnet", "4", "5"},
		"anthropic/claude-sonnet-4-5":                {"anthropic", "claude", "sonnet", "4", "5"},
		"us.anthropic.claude-opus-4-5-20251101-v1:0": {"us", "anthropic", "claude", "opus", "4", "5", "20251101", "v1", "0"},
		"gemini-2.5-flash":                           {"gemini", "2.5", "flash"},
		"qwen3.6-plus":                               {"qwen3.6", "plus"},
		"deepseek/deepseek-v3.1":                     {"deepseek", "deepseek", "v3.1"},
		"claude-sonnet-4-5@20250929":                 {"claude", "sonnet", "4", "5", "20250929"},
		"..gpt..":                                    {"gpt"},
	}
	for in, want := range cases {
		if got := modelNameSegments(in); !reflect.DeepEqual(got, want) {
			t.Errorf("modelNameSegments(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPriceCatalog_LayerPriority(t *testing.T) {
	cat := NewPriceCatalog()

	// No runtime layers: the static table answers.
	p, layer, ok := cat.Lookup("gpt-4o")
	if !ok || layer != PriceLayerStatic || p.InputMicroPer1M != 2_500_000 {
		t.Fatalf("static gpt-4o = %+v (%s, %v)", p, layer, ok)
	}

	cat.SetOnline([]ModelPricing{USDPricing("gpt-4o", 2.1, 8.4)}, PricingSourceModelsDev, "http://mirror", time.Now())
	p, layer, _ = cat.Lookup("gpt-4o")
	if layer != PriceLayerOnline || p.InputMicroPer1M != 2_100_000 {
		t.Fatalf("online should beat static: %+v (%s)", p, layer)
	}

	cat.SetOverrides([]ModelPricing{USDPricing("GPT-4o", 1, 1)})
	p, layer, _ = cat.Lookup("gpt-4o")
	if layer != PriceLayerOverride || p.InputMicroPer1M != 1_000_000 {
		t.Fatalf("override should beat online: %+v (%s)", p, layer)
	}

	// Models absent from upper layers still fall through to static.
	if p, layer, ok := cat.Lookup("deepseek-chat"); !ok || layer != PriceLayerStatic || p.InputMicroPer1M != 270_000 {
		t.Fatalf("deepseek-chat = %+v (%s, %v)", p, layer, ok)
	}
}

func TestPriceCatalog_SegmentFuzzyMatch(t *testing.T) {
	cat := NewPriceCatalog()
	cat.SetOnline([]ModelPricing{
		USDPricing("claude-sonnet-4-5", 3, 15),
		USDPricing("claude-sonnet-4-5-20250929", 3.3, 16.5),
		USDPricing("gpt-5", 1.25, 10),
		USDPricing("gpt-5-mini", 0.25, 2),
		USDPricing("gemini-2.5-flash", 0.3, 2.5),
	}, PricingSourceModelsDev, "", time.Now())

	cases := []struct {
		query string
		want  string
		layer PriceLayer
	}{
		{"anthropic/claude-sonnet-4-5", "claude-sonnet-4-5", PriceLayerOnline},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "claude-sonnet-4-5-20250929", PriceLayerOnline},
		{"claude-sonnet-4-5@20250929", "claude-sonnet-4-5-20250929", PriceLayerOnline},
		{"Claude-Sonnet-4-5-LATEST", "claude-sonnet-4-5", PriceLayerOnline},
		{"gpt-5-mini-2025-08-07", "gpt-5-mini", PriceLayerOnline},
		{"openai/gpt-5-2025-08-07", "gpt-5", PriceLayerOnline},
		{"google/gemini-2.5-flash-preview", "gemini-2.5-flash", PriceLayerOnline},
	}
	for _, c := range cases {
		p, layer, ok := cat.Lookup(c.query)
		if !ok || p.Model != c.want || layer != c.layer {
			t.Errorf("Lookup(%q) = %q (%s, %v), want %q (%s)", c.query, p.Model, layer, ok, c.want, c.layer)
		}
	}

	// "gpt-5.5-turbo" must not degrade to the gpt-5 price: "5.5" is one segment.
	if p, ok := lookupIn([]ModelPricing{USDPricing("gpt-5", 1, 1)}, "gpt-5.5-turbo"); ok {
		t.Errorf("gpt-5.5-turbo should not match gpt-5, got %+v", p)
	}
}

func TestPriceCatalog_SpecificityBeatsLayer(t *testing.T) {
	cat := NewPriceCatalog()
	// A family-level override must not hijack a more specific static row.
	cat.SetOverrides([]ModelPricing{USDPricing("gpt-5", 9, 9)})
	p, layer, ok := cat.Lookup("gpt-5-mini-2025-08-07")
	if !ok || p.Model != "gpt-5-mini" || layer != PriceLayerStatic {
		t.Fatalf("got %q (%s, %v), want static gpt-5-mini", p.Model, layer, ok)
	}
	// Equal specificity: the higher-priority layer wins.
	p, layer, _ = cat.Lookup("gpt-5-2025-08-07")
	if p.Model != "gpt-5" || layer != PriceLayerOverride {
		t.Fatalf("got %q (%s), want override gpt-5", p.Model, layer)
	}
}

func TestPriceCatalog_AmbiguousMatchFallsBack(t *testing.T) {
	cat := NewPriceCatalog()
	cat.SetOnline([]ModelPricing{
		USDPricing("alpha-one", 1, 1),
		USDPricing("beta-two", 2, 2),
	}, PricingSourceModelsDev, "", time.Now())
	if p, _, ok := cat.Lookup("router-alpha-one-vs-beta-two"); ok {
		t.Fatalf("ambiguous name must not resolve, got %+v", p)
	}
	// Same price under two names is not ambiguous.
	cat.SetOnline([]ModelPricing{
		USDPricing("alpha-one", 1, 1),
		USDPricing("beta-two", 1, 1),
	}, PricingSourceModelsDev, "", time.Now())
	if _, _, ok := cat.Lookup("router-alpha-one-vs-beta-two"); !ok {
		t.Fatal("equally priced matches should resolve")
	}
}

func TestService_RecordUsageUsesOnlineLayerWithEvidence(t *testing.T) {
	svc := newTestService(t)
	cat := NewPriceCatalog()
	updated := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	cat.SetOnline([]ModelPricing{USDPricing("claude-sonnet-4-5", 3, 15)}, PricingSourceModelsDev, "", updated)
	svc.catalog = cat

	svc.RecordUsage("ch1", "Channel 1", "anthropic/claude-sonnet-4-5", 1_000_000, 0)
	rec := lastRecord(t, svc)
	ev := rec.PriceEvidence
	if rec.PricingStatus != PricingStatusPriced || ev == nil {
		t.Fatalf("expected a priced record, got %+v", rec)
	}
	if ev.Layer != string(PriceLayerOnline) || ev.CatalogVersion != "models.dev@2026-12-10T08:00:00Z" {
		t.Errorf("unexpected evidence layer/version: %q %q", ev.Layer, ev.CatalogVersion)
	}
	if !strings.HasPrefix(ev.Version, pricingCatalogVersion+":") {
		t.Errorf("fingerprint format changed: %q", ev.Version)
	}
	if rec.CostMicro != 3_000_000 {
		t.Errorf("cost = %d, want 3_000_000", rec.CostMicro)
	}

	// A saved user override wins over the online price.
	table := append(svc.ListPricing(), USDPricing("claude-sonnet-4-5", 1, 1))
	if err := svc.SavePricing(table); err != nil {
		t.Fatalf("SavePricing: %v", err)
	}
	if got := cat.OverrideCount(); got != 1 {
		t.Fatalf("catalog overrides = %d, want 1 (unchanged default rows are not overrides)", got)
	}
	svc.RecordUsage("ch1", "Channel 1", "claude-sonnet-4-5", 1_000_000, 0)
	ev = lastRecord(t, svc).PriceEvidence
	if ev.Layer != string(PriceLayerOverride) || ev.Price.InputMicroPer1M != 1_000_000 || ev.CatalogVersion != "" {
		t.Errorf("override not applied: %+v", ev)
	}
}

func TestService_UneditedTableIsReseededAndNeverOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage_records.json")
	// An install from an older release persisted a stale seeded copy.
	stale := `{"pricing":[{"model":"gpt-4o","input_micro_per_1m":9000000,"output_micro_per_1m":9000000}]}` + "\n"
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := &Service{records: []UsageRecord{}, path: path}
	svc.load()
	svc.initDefaultPricing()
	if len(svc.overrides.entries) != 0 {
		t.Fatalf("seeded table must not produce overrides: %d", len(svc.overrides.entries))
	}
	if got := svc.ListPricing(); len(got) != len(defaultPricing) {
		t.Fatalf("stale seed not refreshed: %d rows", len(got))
	}
	svc.RecordUsage("ch1", "c", "gpt-4o", 1_000_000, 0)
	if ev := lastRecord(t, svc).PriceEvidence; ev.Layer != string(PriceLayerStatic) || ev.Price.InputMicroPer1M != 2_500_000 {
		t.Fatalf("expected current static price, got %+v", ev)
	}

	// A user-saved table survives restarts and keeps overriding.
	if err := svc.SavePricing([]ModelPricing{USDPricing("gpt-4o", 9, 9)}); err != nil {
		t.Fatal(err)
	}
	reloaded := &Service{records: []UsageRecord{}, path: path}
	reloaded.load()
	reloaded.initDefaultPricing()
	if !reloaded.pricingEdited || len(reloaded.ListPricing()) != 1 {
		t.Fatalf("user-edited table not preserved: edited=%v rows=%d", reloaded.pricingEdited, len(reloaded.ListPricing()))
	}
	if p, layer, ok := reloaded.lookupPricingLocked("gpt-4o"); !ok || layer != PriceLayerOverride || p.InputMicroPer1M != 9_000_000 {
		t.Fatalf("override lost after reload: %+v (%s, %v)", p, layer, ok)
	}
}

func TestLookupPricing_UsesDefaultCatalog(t *testing.T) {
	// The package-level lookup used by routing/optimizer must see the default
	// catalog's runtime layers. Restore it so other tests stay static-only.
	saved := DefaultCatalog
	t.Cleanup(func() { DefaultCatalog = saved })
	DefaultCatalog = NewPriceCatalog()
	DefaultCatalog.SetOnline([]ModelPricing{USDPricing("gpt-4o", 2.1, 8.4)}, PricingSourceModelsDev, "", time.Now())
	if p, ok := LookupPricing("openai/gpt-4o"); !ok || p.InputMicroPer1M != 2_100_000 {
		t.Fatalf("LookupPricing ignored the online layer: %+v %v", p, ok)
	}
}

func TestPriceCatalog_DottedVersionFallback(t *testing.T) {
	cat := NewPriceCatalog()
	cat.SetOnline([]ModelPricing{
		USDPricing("claude-opus-5", 5, 25),
		USDPricing("claude-opus-5-5", 4, 20),
		USDPricing("claude-haiku-4-5", 1, 5),
		USDPricing("gpt-4", 30, 60),
		USDPricing("gpt-4.1", 2, 8),
		USDPricing("gemini-2.5-flash", 0.3, 2.5),
	}, PricingSourceModelsDev, "", time.Now())

	hits := []struct{ query, want string }{
		// Aggregator spelling of a vendor's dashed version.
		{"claude-opus-5.5", "claude-opus-5-5"},
		{"anthropic/claude-opus-5.5", "claude-opus-5-5"},
		{"openrouter/anthropic/claude-opus-5.5-20260922", "claude-opus-5-5"},
		{"openai/gpt-4.1-2025-04-14", "gpt-4.1"},
		// Names that already matched keep their primary-pass result.
		{"gemini-2.5-flash-preview", "gemini-2.5-flash"},
		{"claude-opus-5-20260724", "claude-opus-5"},
	}
	for _, h := range hits {
		p, _, ok := cat.Lookup(h.query)
		if !ok || p.Model != h.want {
			t.Errorf("Lookup(%q) = %q (ok=%v), want %q", h.query, p.Model, ok, h.want)
		}
	}

	// The static table has its own "claude-haiku-4.5" row, but once the online
	// catalog prices the model, the online price wins.
	if p, layer, _ := cat.Lookup("claude-haiku-4.5"); p.Model != "claude-haiku-4-5" || layer != PriceLayerOnline {
		t.Errorf("claude-haiku-4.5 = %q (%s), want the online claude-haiku-4-5", p.Model, layer)
	}
	// Without an online snapshot the static alias is the fallback and carries
	// the official price, not a stale one.
	if p, layer, _ := NewPriceCatalog().Lookup("claude-haiku-4.5"); layer != PriceLayerStatic ||
		p.InputMicroPer1M != 1_000_000 || p.OutputMicroPer1M != 5_000_000 {
		t.Errorf("static claude-haiku-4.5 = %d/%d (%s), want the $1/$5 list price", p.InputMicroPer1M, p.OutputMicroPer1M, layer)
	}

	// A dotted version must never be cut in half: these previously fell back
	// to the unknown-model price and still must not pick a shorter family.
	for _, q := range []string{"claude-opus-5.6", "gpt-4.5-turbo", "gemini-2.6-flash"} {
		if p, _, ok := resolvePricing(q, cat.onlineIndex()); ok {
			t.Errorf("Lookup(%q) should not match, got %q", q, p.Model)
		}
	}
}

// Anthropic fast mode bills a premium over the base model. A "-fast" name has
// one more segment than the base row, so the static fast row must win over the
// online base price in every spelling.
func TestPriceCatalog_FastVariantsUseFastPrice(t *testing.T) {
	cat := NewPriceCatalog()
	cat.SetOnline([]ModelPricing{
		USDPricing("claude-opus-5-5", 4, 20),
		USDPricing("claude-opus-5", 5, 25),
		USDPricing("claude-fable-5-2", 8, 40),
	}, PricingSourceModelsDev, "", time.Now())

	cases := []struct {
		query       string
		want        string
		input, outp int64
	}{
		{"claude-opus-5-5-fast", "claude-opus-5-5-fast", 8_000_000, 40_000_000},
		{"claude-opus-5.5-fast", "claude-opus-5-5-fast", 8_000_000, 40_000_000},
		{"anthropic/claude-opus-5.5-fast", "claude-opus-5-5-fast", 8_000_000, 40_000_000},
		{"claude-opus-5-fast", "claude-opus-5-fast", 10_000_000, 50_000_000},
		{"claude-fable-5.2-fast", "claude-fable-5-2-fast", 16_000_000, 80_000_000},
		// The base models keep their own price.
		{"claude-opus-5-5", "claude-opus-5-5", 4_000_000, 20_000_000},
		{"claude-opus-5.5", "claude-opus-5-5", 4_000_000, 20_000_000},
	}
	for _, c := range cases {
		p, _, ok := cat.Lookup(c.query)
		if !ok || p.Model != c.want || p.InputMicroPer1M != c.input || p.OutputMicroPer1M != c.outp {
			t.Errorf("Lookup(%q) = %q %d/%d (ok=%v), want %q %d/%d",
				c.query, p.Model, p.InputMicroPer1M, p.OutputMicroPer1M, ok, c.want, c.input, c.outp)
		}
	}
}

// Prices follow the online catalog without any code or table change: a price
// move upstream must reach every spelling of the model, even ones the static
// table also lists, and the static table only fills what online lacks.
func TestPriceCatalog_OnlinePricesAreAuthoritative(t *testing.T) {
	cat := NewPriceCatalog()
	// Simulated upstream price change: every value differs from the static table.
	cat.SetOnline([]ModelPricing{
		USDPricing("claude-haiku-4-5", 7, 70),
		USDPricing("claude-opus-4-8", 6, 60),
		USDPricing("claude-sonnet-4-5", 9, 90),
		USDPricing("gpt-5", 2, 20),
	}, PricingSourceModelsDev, "", time.Now())

	online := []struct{ query, want string }{
		{"claude-haiku-4-5", "claude-haiku-4-5"},
		{"claude-haiku-4.5", "claude-haiku-4-5"},          // static has this exact alias
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5"}, // static has this dated row
		{"claude-opus-4.8", "claude-opus-4-8"},            // static has this exact alias
		{"claude-sonnet-4-5-20250929", "claude-sonnet-4-5"},
		{"us.anthropic.claude-haiku-4-5-v1:0", "claude-haiku-4-5"},
		{"gpt-5-2025-08-07", "gpt-5"},
	}
	for _, c := range online {
		p, layer, ok := cat.Lookup(c.query)
		if !ok || layer != PriceLayerOnline || p.Model != c.want {
			t.Errorf("Lookup(%q) = %q (%s, ok=%v), want online %q", c.query, p.Model, layer, ok, c.want)
		}
	}

	// A different, separately priced model the online snapshot lacks still
	// comes from the static table instead of borrowing its base model's price.
	static := []struct{ query, want string }{
		{"gpt-5-mini", "gpt-5-mini"},
		{"claude-opus-5-5-fast", "claude-opus-5-5-fast"},
		{"gemini-2.5-flash", "gemini-2.5-flash"},
	}
	for _, c := range static {
		p, layer, ok := cat.Lookup(c.query)
		if !ok || layer != PriceLayerStatic || p.Model != c.want {
			t.Errorf("Lookup(%q) = %q (%s, ok=%v), want static %q", c.query, p.Model, layer, ok, c.want)
		}
	}
}

func TestIsPricedVariantOf(t *testing.T) {
	cases := []struct {
		variant, base string
		want          bool
	}{
		{"claude-opus-5-5-fast", "claude-opus-5-5", true},
		{"gpt-5-mini", "gpt-5", true},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5", false},
		{"claude-haiku-4.5", "claude-haiku-4-5", false},
		{"gpt-4.1-2025-04-14", "gpt-4.1", false},
		{"claude-opus-5-5", "claude-opus-5-5", false},
		{"gemini-2.5-flash", "claude-opus-5", false},
	}
	for _, c := range cases {
		if got := isPricedVariantOf(c.variant, c.base); got != c.want {
			t.Errorf("isPricedVariantOf(%q, %q) = %v, want %v", c.variant, c.base, got, c.want)
		}
	}
}
