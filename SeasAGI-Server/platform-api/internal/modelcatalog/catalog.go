package modelcatalog

import (
	"fmt"
	"math"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MicroPerUSD is the number of micro-dollars in one dollar; catalog prices are all stored as integer micro-dollars per 1M tokens.
const MicroPerUSD = 1_000_000

// Catalog is the YAML representation of data/model-catalog.yaml.
type Catalog struct {
	Version string       `yaml:"version" json:"version"`
	Models  []ModelEntry `yaml:"models" json:"models"`
}

// Pricing is the multi-dimensional structure of model pricing. All fields are integer micro-dollars per 1M tokens;
// missing cache/multimodal dimensions fall back to the input/output ratio on the billing side.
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

// IsZero indicates that the entry has no micro-unit price fields at all.
func (p Pricing) IsZero() bool {
	return p == Pricing{}
}

// USDPer1M converts the micro-unit price to a USD unit price, used only for display and legacy API compatibility.
func USDPer1M(micro int64) float64 {
	return float64(micro) / MicroPerUSD
}

// USDToMicro converts a USD unit price to integer micro-units (rounded, negative values clamped to zero).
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

	// Legacy catalogs have only USD unit prices; these fields are retained for compatible reads and are no longer written after normalization.
	InputPriceUSDPer1M  float64 `yaml:"input_price_usd_per_1m" json:"input_price_usd_per_1m,omitempty"`
	OutputPriceUSDPer1M float64 `yaml:"output_price_usd_per_1m" json:"output_price_usd_per_1m,omitempty"`
}

// SupportedEndpoints is the whitelist of endpoints the catalog may declare. Any unlisted endpoint must be added here first.
var SupportedEndpoints = map[string]bool{
	"chat/completions":     true,
	"responses":            true,
	"anthropic":            true,
	"gemini":               true,
	"embeddings":           true,
	"rerank":               true,
	"images/generations":   true,
	"audio/speech":         true,
	"audio/transcriptions": true,
}

// ValidationError aggregates all problems in the catalog, exposing them at once at startup instead of failing one by one.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid model catalog: " + strings.Join(e.Problems, "; ")
}

// ParseCatalog parses and normalizes the catalog YAML: legacy-format USD unit prices and endpoints in metadata
// are converted to the new structure, then full validation is performed.
func ParseCatalog(data []byte) (*Catalog, error) {
	var catalog Catalog
	if err := yaml.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("parse catalog yaml: %w", err)
	}
	for i := range catalog.Models {
		normalizeEntry(&catalog.Models[i])
	}
	if err := ValidateCatalog(&catalog); err != nil {
		return nil, err
	}
	return &catalog, nil
}

// normalizeEntry fills legacy fields into the new structure: pricing takes precedence, falling back to USD unit prices when missing;
// endpoints/source are read compatibly from metadata when missing. It also normalizes empty lists/maps to
// non-nil values, avoiding them becoming JSON null after being written to the database.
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

// ValidateCatalog validates uniqueness, pricing, endpoints, and dates. Any invalid entry causes loading to fail,
// consistent with secpolicy's "configuration error means startup failure" style.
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

	// An alias must not collide with any existing model name (check both directions).
	for alias, owner := range seenAliases {
		if seenNames[alias] && alias != owner {
			problems = append(problems, fmt.Sprintf("alias %q collides with an existing model name", alias))
		}
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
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
