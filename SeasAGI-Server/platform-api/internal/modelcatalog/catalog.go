package modelcatalog

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MicroPerUSD is the number of micro-dollars in one US dollar; catalog prices are always stored as integer micro-dollars per 1M tokens.
const MicroPerUSD = 1_000_000

// Catalog is the YAML representation of data/model-catalog.yaml.
// The catalog has three layers: models are upstream inventory, routes are the client-facing aliases and routing, and model-level aliases act as
// compatibility entry points that are automatically upgraded to derived routes during parsing.
type Catalog struct {
	Version string       `yaml:"version" json:"version"`
	Routes  []Route      `yaml:"routes" json:"routes"`
	Models  []ModelEntry `yaml:"models" json:"models"`
}

// Pricing is the multi-dimensional price structure for a model. Every field is an integer number of micro-dollars per 1M tokens,
// and missing cache/multimodal dimensions fall back to the input/output ratio on the billing side.
type Pricing struct {
	InputMicroPer1M        int64 `yaml:"input_micro_per_1m" json:"input_micro_per_1m"`
	OutputMicroPer1M       int64 `yaml:"output_micro_per_1m" json:"output_micro_per_1m"`
	CacheReadMicroPer1M    int64 `yaml:"cache_read_micro_per_1m" json:"cache_read_micro_per_1m"`
	CacheWrite5mMicroPer1M int64 `yaml:"cache_write_5m_micro_per_1m" json:"cache_write_5m_micro_per_1m"`
	CacheWrite1hMicroPer1M int64 `yaml:"cache_write_1h_micro_per_1m" json:"cache_write_1h_micro_per_1m"`
	ImageMicroPer1M        int64 `yaml:"image_micro_per_1m" json:"image_micro_per_1m"`
	AudioMicroPer1M        int64 `yaml:"audio_micro_per_1m" json:"audio_micro_per_1m"`
	ReasoningMicroPer1M    int64 `yaml:"reasoning_micro_per_1m" json:"reasoning_micro_per_1m"`
	RequestFixedMicro      int64 `yaml:"request_fixed_micro" json:"request_fixed_micro"`
}

// IsZero reports whether the entry has no micro-unit price fields at all.
func (p Pricing) IsZero() bool {
	return p == Pricing{}
}

// USDPer1M converts a micro-unit price to a dollar price; used only for display and legacy API compatibility.
func USDPer1M(micro int64) float64 {
	return float64(micro) / MicroPerUSD
}

// USDToMicro converts a dollar price to integer micro-units (rounded, negatives clamped to zero).
func USDToMicro(usd float64) int64 {
	if usd <= 0 {
		return 0
	}
	return int64(math.Round(usd * MicroPerUSD))
}

// ModelEntry describes a single model in the catalog.
type ModelEntry struct {
	Name                string            `yaml:"name" json:"model_id"`
	DisplayName         string            `yaml:"display_name" json:"display_name"`
	Description         string            `yaml:"description" json:"description"`
	Category            string            `yaml:"category" json:"category"`
	Family              string            `yaml:"family" json:"family"`
	Provider            string            `yaml:"provider" json:"provider"`
	Modality            string            `yaml:"modality" json:"modality"`
	ContextWindow       int               `yaml:"context_window" json:"context_window"`
	MaxOutputTokens     int               `yaml:"max_output_tokens" json:"max_output_tokens"`
	InputModalities     []string          `yaml:"input_modalities" json:"input_modalities"`
	OutputModalities    []string          `yaml:"output_modalities" json:"output_modalities"`
	Capabilities        []string          `yaml:"capabilities" json:"capabilities"`
	SupportedParameters []string          `yaml:"supported_parameters" json:"supported_parameters"`
	Metadata            map[string]string `yaml:"metadata" json:"metadata"`

	Pricing      Pricing  `yaml:"pricing" json:"pricing"`
	Endpoints    []string `yaml:"endpoints" json:"endpoints"`
	Source       string   `yaml:"source" json:"source"`
	UpdatedAt    string   `yaml:"updated_at" json:"updated_at"`
	DeprecatedAt string   `yaml:"deprecated_at" json:"deprecated_at"`
	Aliases      []string `yaml:"aliases" json:"aliases"`

	// Older catalogs only had dollar prices; the field is kept for compatible reads and is no longer written after normalization.
	InputPriceUSDPer1M  float64 `yaml:"input_price_usd_per_1m" json:"input_price_usd_per_1m,omitempty"`
	OutputPriceUSDPer1M float64 `yaml:"output_price_usd_per_1m" json:"output_price_usd_per_1m,omitempty"`
}

// SupportedEndpoints is the whitelist of endpoints a catalog may declare. Any new endpoint must be added here first.
var SupportedEndpoints = map[string]bool{
	"chat/completions":     true,
	"responses":            true,
	"anthropic":            true,
	"gemini":               true,
	"embeddings":           true,
	"rerank":               true,
	"images/generations":   true,
	"images/edits":         true,
	"images/variations":    true,
	"audio/speech":         true,
	"audio/transcriptions": true,
	"audio/translations":   true,
}

// RouteTarget is one upstream inventory target behind an alias; a larger Weight wins.
// An empty Endpoints inherits the endpoints declared by the target model.
type RouteTarget struct {
	Model     string   `yaml:"model" json:"model"`
	Provider  string   `yaml:"provider" json:"provider"`
	Weight    int      `yaml:"weight" json:"weight"`
	Endpoints []string `yaml:"endpoints" json:"endpoints"`
}

// Route is the client-facing alias layer. When a declaration is left empty it is inherited from the upstream inventory entry of the primary target,
// so aliases follow inventory upgrades automatically without maintaining the capability list again.
// Derived=true means the route is auto-derived from a model name or model-level aliases and is not enforced during admission.
type Route struct {
	Alias               string        `yaml:"alias" json:"alias"`
	DisplayName         string        `yaml:"display_name" json:"display_name"`
	Description         string        `yaml:"description" json:"description"`
	Category            string        `yaml:"category" json:"category"`
	Endpoints           []string      `yaml:"endpoints" json:"endpoints"`
	Capabilities        []string      `yaml:"capabilities" json:"capabilities"`
	InputModalities     []string      `yaml:"input_modalities" json:"input_modalities"`
	OutputModalities    []string      `yaml:"output_modalities" json:"output_modalities"`
	SupportedParameters []string      `yaml:"supported_parameters" json:"supported_parameters"`
	ContextWindow       int           `yaml:"context_window" json:"context_window"`
	MaxOutputTokens     int           `yaml:"max_output_tokens" json:"max_output_tokens"`
	Targets             []RouteTarget `yaml:"targets" json:"targets"`
	Derived             bool          `yaml:"-" json:"derived"`
}

// PrimaryModel returns the target model name with the highest weight, or an empty string when there are no targets.
func (r Route) PrimaryModel() string {
	if len(r.Targets) == 0 {
		return ""
	}
	return r.Targets[0].Model
}

// TargetModels returns all target model names in priority order.
func (r Route) TargetModels() []string {
	out := make([]string, 0, len(r.Targets))
	for _, t := range r.Targets {
		if t.Model != "" {
			out = append(out, t.Model)
		}
	}
	return out
}

// ResolveRoute looks up a route by alias (derived routes included).
func (c *Catalog) ResolveRoute(alias string) (Route, bool) {
	if c == nil || alias == "" {
		return Route{}, false
	}
	for _, r := range c.Routes {
		if r.Alias == alias {
			return r, true
		}
	}
	return Route{}, false
}

// ValidationError aggregates every problem in the catalog so they surface at startup instead of failing one by one.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid model catalog: " + strings.Join(e.Problems, "; ")
}

// ParseCatalog parses and normalizes the catalog YAML: legacy dollar prices and endpoints inside metadata
// are converted to the new shape, then full validation runs.
func ParseCatalog(data []byte) (*Catalog, error) {
	var catalog Catalog
	if err := yaml.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("parse catalog yaml: %w", err)
	}
	for i := range catalog.Models {
		normalizeEntry(&catalog.Models[i])
	}
	normalizeRoutes(&catalog)
	if err := ValidateCatalog(&catalog); err != nil {
		return nil, err
	}
	return &catalog, nil
}

// normalizeRoutes normalizes the alias layer:
//  1. target weight defaults to 100 and targets are stably sorted by descending weight so the primary target is deterministic;
//  2. undeclared endpoints/capabilities/modalities/parameters/context are inherited from the primary target's inventory entry;
//  3. routes are derived for model names and model-level aliases that were not declared explicitly, making old catalogs three-layered without edits.
func normalizeRoutes(catalog *Catalog) {
	inventory := make(map[string]ModelEntry, len(catalog.Models))
	for _, m := range catalog.Models {
		inventory[m.Name] = m
	}

	declared := make(map[string]bool, len(catalog.Routes))
	for i := range catalog.Routes {
		r := &catalog.Routes[i]
		r.Alias = strings.TrimSpace(r.Alias)
		for j := range r.Targets {
			t := &r.Targets[j]
			t.Model = strings.TrimSpace(t.Model)
			t.Provider = strings.TrimSpace(t.Provider)
			if t.Weight <= 0 {
				t.Weight = 100
			}
			if t.Provider == "" {
				t.Provider = inventory[t.Model].Provider
			}
			t.Endpoints = nonNilStrings(t.Endpoints)
		}
		sort.SliceStable(r.Targets, func(a, b int) bool {
			return r.Targets[a].Weight > r.Targets[b].Weight
		})
		inheritRouteDeclarations(r, inventory[r.PrimaryModel()])
		declared[r.Alias] = true
	}

	// Derived route: the alias matches an inventory model name, or comes from a compatibility declaration in model-level aliases.
	for _, m := range catalog.Models {
		names := append([]string{m.Name}, m.Aliases...)
		for _, name := range names {
			if name == "" || declared[name] {
				continue
			}
			r := Route{
				Alias:       name,
				DisplayName: m.DisplayName,
				Description: m.Description,
				Category:    m.Category,
				Targets: []RouteTarget{{
					Model:     m.Name,
					Provider:  m.Provider,
					Weight:    100,
					Endpoints: append([]string{}, m.Endpoints...),
				}},
				Derived: true,
			}
			inheritRouteDeclarations(&r, m)
			catalog.Routes = append(catalog.Routes, r)
			declared[name] = true
		}
	}
}

// inheritRouteDeclarations fills the alias layer's undeclared fields from the primary target's inventory entry.
func inheritRouteDeclarations(r *Route, m ModelEntry) {
	r.Endpoints = nonNilStrings(r.Endpoints)
	r.Capabilities = nonNilStrings(r.Capabilities)
	r.InputModalities = nonNilStrings(r.InputModalities)
	r.OutputModalities = nonNilStrings(r.OutputModalities)
	r.SupportedParameters = nonNilStrings(r.SupportedParameters)
	if r.DisplayName == "" {
		r.DisplayName = m.DisplayName
	}
	if r.Description == "" {
		r.Description = m.Description
	}
	if r.Category == "" {
		r.Category = m.Category
	}
	if len(r.Endpoints) == 0 {
		r.Endpoints = append([]string{}, m.Endpoints...)
	}
	if len(r.Capabilities) == 0 {
		r.Capabilities = append([]string{}, m.Capabilities...)
	}
	if len(r.InputModalities) == 0 {
		r.InputModalities = append([]string{}, m.InputModalities...)
	}
	if len(r.OutputModalities) == 0 {
		r.OutputModalities = append([]string{}, m.OutputModalities...)
	}
	if len(r.SupportedParameters) == 0 {
		r.SupportedParameters = append([]string{}, m.SupportedParameters...)
	}
	if r.ContextWindow == 0 {
		r.ContextWindow = m.ContextWindow
	}
	if r.MaxOutputTokens == 0 {
		r.MaxOutputTokens = m.MaxOutputTokens
	}
}

// normalizeEntry folds legacy fields into the new structure: pricing wins, otherwise it falls back to the dollar price;
// missing endpoints/source are read from metadata for compatibility. Empty lists/maps are also normalized to
// non-nil values so they do not become JSON null after being written to the database.
func normalizeEntry(m *ModelEntry) {
	if m.Metadata == nil {
		m.Metadata = map[string]string{}
	}
	m.InputModalities = nonNilStrings(m.InputModalities)
	m.OutputModalities = nonNilStrings(m.OutputModalities)
	m.Capabilities = nonNilStrings(m.Capabilities)
	m.SupportedParameters = nonNilStrings(m.SupportedParameters)
	m.Endpoints = nonNilStrings(m.Endpoints)
	m.Aliases = nonNilStrings(m.Aliases)
	if m.Pricing.IsZero() && (m.InputPriceUSDPer1M != 0 || m.OutputPriceUSDPer1M != 0) {
		m.Pricing.InputMicroPer1M = USDToMicro(m.InputPriceUSDPer1M)
		m.Pricing.OutputMicroPer1M = USDToMicro(m.OutputPriceUSDPer1M)
	}
	if len(m.Endpoints) == 0 && m.Metadata != nil {
		if raw := strings.TrimSpace(m.Metadata["endpoints"]); raw != "" {
			for _, part := range strings.Split(raw, ",") {
				if v := strings.TrimSpace(part); v != "" {
					m.Endpoints = append(m.Endpoints, v)
				}
			}
		}
	}
	if m.Source == "" && m.Metadata != nil {
		m.Source = m.Metadata["source"]
	}
	if m.Source == "" {
		m.Source = "seasagi-standard-catalog"
	}
}

// ValidateCatalog validates uniqueness, prices, endpoints, and dates. Any violation makes loading fail,
// matching secpolicy's "a config error is a startup failure" style.
func ValidateCatalog(catalog *Catalog) error {
	if catalog == nil {
		return &ValidationError{Problems: []string{"catalog is nil"}}
	}
	var problems []string
	seenNames := make(map[string]bool, len(catalog.Models))
	seenAliases := make(map[string]string, len(catalog.Models))

	for i, m := range catalog.Models {
		where := fmt.Sprintf("models[%d]", i)
		if strings.TrimSpace(m.Name) == "" {
			problems = append(problems, where+": name is required")
			continue
		}
		where = fmt.Sprintf("model %q", m.Name)
		if seenNames[m.Name] {
			problems = append(problems, where+": duplicate name")
		}
		seenNames[m.Name] = true
		if strings.TrimSpace(m.Provider) == "" {
			problems = append(problems, where+": provider is required")
		}
		if m.Pricing.InputMicroPer1M < 0 || m.Pricing.OutputMicroPer1M < 0 {
			problems = append(problems, where+": price must not be negative")
		}
		for _, ep := range m.Endpoints {
			if !SupportedEndpoints[ep] {
				problems = append(problems, fmt.Sprintf("%s: unsupported endpoint %q", where, ep))
			}
		}
		if m.UpdatedAt == "" {
			problems = append(problems, where+": updated_at is required")
		} else if !isCatalogDate(m.UpdatedAt) {
			problems = append(problems, fmt.Sprintf("%s: updated_at %q must be YYYY-MM-DD", where, m.UpdatedAt))
		}
		if m.DeprecatedAt != "" && !isCatalogDate(m.DeprecatedAt) {
			problems = append(problems, fmt.Sprintf("%s: deprecated_at %q must be YYYY-MM-DD", where, m.DeprecatedAt))
		}
		for _, alias := range m.Aliases {
			if alias == "" {
				problems = append(problems, where+": alias must not be empty")
				continue
			}
			if alias == m.Name {
				problems = append(problems, fmt.Sprintf("%s: alias %q duplicates its own name", where, alias))
			}
			if owner, ok := seenAliases[alias]; ok && owner != m.Name {
				problems = append(problems, fmt.Sprintf("%s: alias %q already used by %q", where, alias, owner))
			}
			seenAliases[alias] = m.Name
		}
	}

	// An alias must not conflict with any existing model name (checked in both directions).
	for alias, owner := range seenAliases {
		if seenNames[alias] && alias != owner {
			problems = append(problems, fmt.Sprintf("alias %q collides with an existing model name", alias))
		}
	}

	inventory := make(map[string]ModelEntry, len(catalog.Models))
	for _, m := range catalog.Models {
		inventory[m.Name] = m
	}
	// Alias layer validation: targets must exist in the inventory, aliases must be unique, and declarations cannot exceed the target's capabilities.
	// A subset declaration is allowed (an alias may intentionally narrow capabilities); a superset is a config error.
	seenRouteAliases := make(map[string]bool, len(catalog.Routes))
	for i, r := range catalog.Routes {
		where := fmt.Sprintf("routes[%d]", i)
		alias := strings.TrimSpace(r.Alias)
		if alias == "" {
			problems = append(problems, where+": alias is required")
			continue
		}
		where = fmt.Sprintf("route %q", alias)
		if seenRouteAliases[alias] {
			problems = append(problems, where+": duplicate alias")
		}
		seenRouteAliases[alias] = true
		if len(r.Targets) == 0 {
			problems = append(problems, where+": at least one target is required")
			continue
		}
		if seenNames[alias] && alias != r.PrimaryModel() {
			problems = append(problems, where+": alias collides with an existing model name")
		}
		for _, ep := range r.Endpoints {
			if !SupportedEndpoints[ep] {
				problems = append(problems, fmt.Sprintf("%s: unsupported endpoint %q", where, ep))
			}
		}
		var primary ModelEntry
		for _, target := range r.Targets {
			if target.Model == "" {
				problems = append(problems, where+": target model is required")
				continue
			}
			inv, ok := inventory[target.Model]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: target model %q not found in models inventory", where, target.Model))
				continue
			}
			if target.Model == r.PrimaryModel() {
				primary = inv
			}
			if target.Weight < 0 {
				problems = append(problems, fmt.Sprintf("%s: target %q weight must not be negative", where, target.Model))
			}
			for _, ep := range target.Endpoints {
				if !SupportedEndpoints[ep] {
					problems = append(problems, fmt.Sprintf("%s: target %q unsupported endpoint %q", where, target.Model, ep))
				}
			}
		}
		if primary.Name == "" {
			continue
		}
		problems = append(problems, subsetProblems(where, "endpoint", r.Endpoints, primary.Endpoints)...)
		problems = append(problems, subsetProblems(where, "capability", r.Capabilities, primary.Capabilities)...)
		problems = append(problems, subsetProblems(where, "input modality", r.InputModalities, primary.InputModalities)...)
		problems = append(problems, subsetProblems(where, "supported parameter", r.SupportedParameters, primary.SupportedParameters)...)
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// subsetProblems checks that alias-layer declarations do not exceed the primary target's inventory capability declarations.
// An empty declaration on the inventory side means "undeclared"; no restriction is applied so old catalogs keep working.
func subsetProblems(where, label string, declared, available []string) []string {
	if len(declared) == 0 || len(available) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(available))
	for _, v := range available {
		allowed[v] = true
	}
	var problems []string
	for _, v := range declared {
		if !allowed[v] {
			problems = append(problems, fmt.Sprintf("%s: %s %q is not declared by the target model", where, label, v))
		}
	}
	return problems
}

func isCatalogDate(v string) bool {
	_, err := time.Parse("2006-01-02", v)
	return err == nil
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
