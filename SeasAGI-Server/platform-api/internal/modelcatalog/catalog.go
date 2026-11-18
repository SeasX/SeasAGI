package modelcatalog

import (
	"fmt"
	"math"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MicroPerUSD 是一美元包含的微美元数量；目录价格全部以整数微美元/1M token 存储。
const MicroPerUSD = 1_000_000

// Catalog is the YAML representation of data/model-catalog.yaml.
type Catalog struct {
	Version string       `yaml:"version" json:"version"`
	Models  []ModelEntry `yaml:"models" json:"models"`
}

// Pricing 是模型价格的多维结构。所有字段都是整数微美元/1M token，
// 缺失的缓存/多模态维度在计费侧回退到 input/output 比例。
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

// IsZero 表示该条目没有任何微单位价格字段。
func (p Pricing) IsZero() bool {
	return p == Pricing{}
}

// USDPer1M 把微单位价格换算为美元单价，仅用于展示与兼容旧 API。
func USDPer1M(micro int64) float64 {
	return float64(micro) / MicroPerUSD
}

// USDToMicro 把美元单价换算为整数微单位（四舍五入，负数归零）。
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

	// 旧版目录只有美元单价；保留字段用于兼容读取，归一后不再写入。
	InputPriceUSDPer1M  float64 `yaml:"input_price_usd_per_1m" json:"input_price_usd_per_1m,omitempty"`
	OutputPriceUSDPer1M float64 `yaml:"output_price_usd_per_1m" json:"output_price_usd_per_1m,omitempty"`
}

// SupportedEndpoints 是目录允许声明的端点白名单。未列出的端点必须先扩展这里。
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

// ValidationError 汇总目录中的所有问题，启动时一次性暴露而不是逐条失败。
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid model catalog: " + strings.Join(e.Problems, "; ")
}

// ParseCatalog 解析并归一目录 YAML：旧格式的美元单价、metadata 内的 endpoints
// 都会转换成新结构，然后执行完整校验。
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

// normalizeEntry 把旧字段补进新结构：pricing 优先，缺失时回退到美元单价；
// endpoints/source 缺失时从 metadata 兼容读取。同时把空列表/空 map 归一为
// 非 nil 值，避免写入数据库后变成 JSON null。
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

// ValidateCatalog 校验唯一性、价格、端点与日期。任何一条不合法都会让加载失败，
// 与 secpolicy 的「配置错误即启动失败」风格保持一致。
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

	// alias 不得与任何已有 model name 冲突（两个方向都要检查）。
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
