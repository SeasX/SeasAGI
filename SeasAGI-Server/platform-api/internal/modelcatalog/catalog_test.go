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

// Legacy catalogs only have dollar prices and metadata.endpoints; parsing must upgrade them to the new structure automatically.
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

// Without routes in a legacy catalog, model names and model-level aliases must be upgraded to derived routes automatically.
func TestParseCatalogDerivesRoutes(t *testing.T) {
	yaml := `
version: 2
models:
  - name: "gpt-4o"
    display_name: "GPT-4o"
    provider: "openai"
    context_window: 128000
    capabilities: ["chat", "vision"]
    supported_parameters: ["temperature", "tools"]
    aliases: ["gpt-4o-latest"]
    pricing: {input_micro_per_1m: 1, output_micro_per_1m: 2}
    endpoints: ["chat/completions", "responses"]
    updated_at: "2026-11-18"
`
	catalog, err := ParseCatalog([]byte(yaml))
	if err != nil {
		t.Fatalf("ParseCatalog failed: %v", err)
	}
	if len(catalog.Routes) != 2 {
		t.Fatalf("expected 2 derived routes, got %d: %+v", len(catalog.Routes), catalog.Routes)
	}
	for _, alias := range []string{"gpt-4o", "gpt-4o-latest"} {
		route, ok := catalog.ResolveRoute(alias)
		if !ok {
			t.Fatalf("missing derived route %q", alias)
		}
		if !route.Derived {
			t.Fatalf("route %q must be marked derived", alias)
		}
		if route.PrimaryModel() != "gpt-4o" {
			t.Fatalf("route %q primary = %q", alias, route.PrimaryModel())
		}
		if len(route.InputModalities) != 0 {
			t.Fatalf("route %q should inherit empty modalities", alias)
		}
		if route.ContextWindow != 128000 || len(route.SupportedParameters) != 2 {
			t.Fatalf("route %q declarations not inherited: %+v", alias, route)
		}
	}
}

// An explicit alias layer picks the primary target by weight and inherits undeclared capabilities from it.
func TestParseCatalogExplicitRouteInheritsAndSorts(t *testing.T) {
	yaml := `
version: 2
routes:
  - alias: "chat-fast"
    display_name: "Fast chat"
    input_modalities: ["text"]
    targets:
      - model: "qwen-turbo"
        weight: 10
      - model: "gpt-4o-mini"
        weight: 50
models:
  - name: "gpt-4o-mini"
    display_name: "GPT-4o mini"
    provider: "openai"
    context_window: 128000
    capabilities: ["chat", "vision", "tools"]
    supported_parameters: ["temperature", "tools"]
    input_modalities: ["text", "image"]
    pricing: {input_micro_per_1m: 1, output_micro_per_1m: 2}
    endpoints: ["chat/completions", "responses"]
    updated_at: "2026-11-18"
  - name: "qwen-turbo"
    provider: "qwen"
    context_window: 8192
    capabilities: ["chat"]
    supported_parameters: ["temperature"]
    input_modalities: ["text"]
    pricing: {input_micro_per_1m: 1, output_micro_per_1m: 2}
    endpoints: ["chat/completions"]
    updated_at: "2026-11-18"
`
	catalog, err := ParseCatalog([]byte(yaml))
	if err != nil {
		t.Fatalf("ParseCatalog failed: %v", err)
	}
	route, ok := catalog.ResolveRoute("chat-fast")
	if !ok {
		t.Fatal("explicit route chat-fast not found")
	}
	if route.Derived {
		t.Fatal("explicit route must not be marked derived")
	}
	if route.PrimaryModel() != "gpt-4o-mini" {
		t.Fatalf("primary target must follow weight order, got %q", route.PrimaryModel())
	}
	if got := route.TargetModels(); len(got) != 2 || got[0] != "gpt-4o-mini" || got[1] != "qwen-turbo" {
		t.Fatalf("unexpected target order: %v", got)
	}
	if len(route.InputModalities) != 1 || route.InputModalities[0] != "text" {
		t.Fatalf("explicit declaration must win: %v", route.InputModalities)
	}
	if len(route.Capabilities) != 3 || route.ContextWindow != 128000 {
		t.Fatalf("missing declarations not inherited: %+v", route)
	}
}

func TestParseCatalogRejectsInvalidRoutes(t *testing.T) {
	base := modelYAML("gpt-4o", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`,
		`capabilities: ["chat"]`, `endpoints: ["chat/completions"]`, `updated_at: "2026-11-18"`)
	cases := []struct {
		name   string
		routes string
		want   string
	}{
		{
			name:   "missing alias",
			routes: "  - targets: [{model: gpt-4o}]\n",
			want:   "alias is required",
		},
		{
			name:   "duplicate alias",
			routes: "  - alias: dup\n    targets: [{model: gpt-4o}]\n  - alias: dup\n    targets: [{model: gpt-4o}]\n",
			want:   "duplicate alias",
		},
		{
			name:   "missing target",
			routes: "  - alias: ghost\n    targets: [{model: does-not-exist}]\n",
			want:   "not found in models inventory",
		},
		{
			name:   "no target",
			routes: "  - alias: empty\n    targets: []\n",
			want:   "at least one target is required",
		},
		{
			name:   "alias collides with other model",
			routes: "  - alias: gpt-4o\n    targets: [{model: other}]\n",
			want:   "collides with an existing model name",
		},
		{
			name:   "capability outside target",
			routes: "  - alias: vision-alias\n    capabilities: [\"vision\"]\n    targets: [{model: gpt-4o}]\n",
			want:   "capability \"vision\" is not declared by the target model",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			extra := ""
			if tc.name == "alias collides with other model" {
				extra = modelYAML("other", `pricing: {input_micro_per_1m: 1, output_micro_per_1m: 1}`, `updated_at: "2026-11-18"`)
			}
			doc := "version: 2\nroutes:\n" + tc.routes + "models:\n" + base + extra
			_, err := ParseCatalog([]byte(doc))
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}

// P3: media editing/translation endpoints must be accepted by the community catalog, consistent with the enterprise baseline.
func TestSupportedEndpointsIncludesMediaEditing(t *testing.T) {
	for _, ep := range []string{
		"images/generations", "images/edits", "images/variations",
		"audio/speech", "audio/transcriptions", "audio/translations",
	} {
		if !SupportedEndpoints[ep] {
			t.Fatalf("media endpoint %q not supported by catalog", ep)
		}
	}

	doc := `
version: 2
models:
  - name: "image-edit-model"
    provider: "openai"
    endpoints: ["images/edits", "images/variations"]
    updated_at: "2026-12-04"
`
	catalog, err := ParseCatalog([]byte(doc))
	if err != nil {
		t.Fatalf("ParseCatalog rejected media editing endpoints: %v", err)
	}
	if got := catalog.Models[0].Endpoints; len(got) != 2 || got[0] != "images/edits" {
		t.Fatalf("unexpected endpoints: %v", got)
	}
}
