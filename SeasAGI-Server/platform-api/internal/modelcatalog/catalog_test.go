package modelcatalog

import (
	"os"
	"strings"
	"testing"
)

const validCatalogYAML = `
version: 1
models:
  - name: "gpt-4o"
    display_name: "GPT-4o"
    provider: "openai"
    modality: "chat"
    pricing:
      input_micro_per_1m: 2500000
      output_micro_per_1m: 10000000
    endpoints: ["chat/completions", "responses"]
    source: "seasagi-standard-catalog"
    updated_at: "2026-11-18"
`

func TestParseCatalogValid(t *testing.T) {
	catalog, err := ParseCatalog([]byte(validCatalogYAML))
	if err != nil {
		t.Fatalf("ParseCatalog failed: %v", err)
	}
	if len(catalog.Models) != 1 {
		t.Fatalf("expected 1 model, got %d", len(catalog.Models))
	}
	m := catalog.Models[0]
	if m.Pricing.InputMicroPer1M != 2_500_000 || m.Pricing.OutputMicroPer1M != 10_000_000 {
		t.Fatalf("unexpected pricing: %+v", m.Pricing)
	}
	if len(m.Endpoints) != 2 || m.Endpoints[0] != "chat/completions" {
		t.Fatalf("unexpected endpoints: %v", m.Endpoints)
	}
}

// The legacy catalog has only USD unit prices and metadata.endpoints; parsing must automatically upgrade it to the new structure.
func TestParseCatalogLegacyFormat(t *testing.T) {
	legacy := `
version: 1
models:
  - name: "legacy-model"
    provider: "openai"
    input_price_usd_per_1m: 2.5
    output_price_usd_per_1m: 10
    updated_at: "2026-11-18"
    metadata:
      source: "seasagi-standard-catalog"
      endpoints: "chat/completions,responses"
`
	catalog, err := ParseCatalog([]byte(legacy))
	if err != nil {
		t.Fatalf("ParseCatalog legacy failed: %v", err)
	}
	m := catalog.Models[0]
	if m.Pricing.InputMicroPer1M != 2_500_000 || m.Pricing.OutputMicroPer1M != 10_000_000 {
		t.Fatalf("legacy USD price not converted: %+v", m.Pricing)
	}
	if len(m.Endpoints) != 2 {
		t.Fatalf("legacy metadata endpoints not converted: %v", m.Endpoints)
	}
	if m.Source != "seasagi-standard-catalog" {
		t.Fatalf("legacy metadata source not converted: %q", m.Source)
	}
}

func TestParseCatalogRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "duplicate name",
			yaml: modelYAML("dup", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `updated_at: "2026-11-18"`) +
				modelYAML("dup", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `updated_at: "2026-11-18"`),
			want: "duplicate name",
		},
		{
			name: "negative price",
			yaml: modelYAML("neg", `pricing: {input_micro_per_1m: -1, output_micro_per_1m: 1}`, `updated_at: "2026-11-18"`),
			want: "must not be negative",
		},
		{
			name: "unsupported endpoint",
			yaml: modelYAML("ep", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `endpoints: ["videos"]`, `updated_at: "2026-11-18"`),
			want: "unsupported endpoint",
		},
		{
			name: "missing updated_at",
			yaml: modelYAML("nodate", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`),
			want: "updated_at is required",
		},
		{
			name: "bad updated_at",
			yaml: modelYAML("baddate", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `updated_at: "11/18/2026"`),
			want: "must be YYYY-MM-DD",
		},
		{
			name: "alias collides with name",
			yaml: modelYAML("a", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `updated_at: "2026-11-18"`) +
				modelYAML("b", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `aliases: ["a"]`, `updated_at: "2026-11-18"`),
			want: "collides with an existing model name",
		},
		{
			name: "duplicate alias across models",
			yaml: modelYAML("a", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `aliases: ["shared"]`, `updated_at: "2026-11-18"`) +
				modelYAML("b", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `aliases: ["shared"]`, `updated_at: "2026-11-18"`),
			want: "already used by",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCatalog([]byte("version: 1\nmodels:\n" + tc.yaml))
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}

func modelYAML(name string, extra ...string) string {
	var b strings.Builder
	b.WriteString("  - name: \"" + name + "\"\n")
	b.WriteString("    provider: \"openai\"\n")
	for _, line := range extra {
		b.WriteString("    " + line + "\n")
	}
	return b.String()
}

// The catalog actually shipped in the repository must pass startup validation.
func TestShippedCatalogIsValid(t *testing.T) {
	path, err := findCatalogFile()
	if err != nil {
		t.Skipf("catalog file not found: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read catalog failed: %v", err)
	}
	catalog, err := ParseCatalog(data)
	if err != nil {
		t.Fatalf("shipped catalog is invalid: %v", err)
	}
	if len(catalog.Models) == 0 {
		t.Fatal("shipped catalog must not be empty")
	}
}
