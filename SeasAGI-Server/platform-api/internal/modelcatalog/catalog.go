package modelcatalog

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MicroPerUSD 是一美元包含的微美元数量；目录价格全部以整数微美元/1M token 存储。
const MicroPerUSD = 1_000_000

// Catalog is the YAML representation of data/model-catalog.yaml.
// 目录分三层：models 是上游库存，routes 是对外别名与路由，模型级 aliases 作为
// 兼容入口在解析时自动升级为派生路由。
type Catalog struct {
	Version string       `yaml:"version" json:"version"`
	Routes  []Route      `yaml:"routes" json:"routes"`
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
	"images/edits":         true,
	"images/variations":    true,
	"audio/speech":         true,
	"audio/transcriptions": true,
	"audio/translations":   true,
}

// RouteTarget 是别名背后的一个上游库存目标；Weight 越大越优先。
// Endpoints 留空表示继承目标模型声明的端点。
type RouteTarget struct {
	Model     string   `yaml:"model" json:"model"`
	Provider  string   `yaml:"provider" json:"provider"`
	Weight    int      `yaml:"weight" json:"weight"`
	Endpoints []string `yaml:"endpoints" json:"endpoints"`
}

// Route 是面向客户端的别名层。声明字段留空时从主目标的上游库存条目继承，
// 因此库存升级后别名会自动跟随，无需重复维护能力清单。
// Derived=true 表示由模型名/模型级 aliases 自动派生，不参与准入强制。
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

// PrimaryModel 返回权重最高的目标模型名；目标为空时返回空串。
func (r Route) PrimaryModel() string {
	if len(r.Targets) == 0 {
		return ""
	}
	return r.Targets[0].Model
}

// TargetModels 按优先级返回全部目标模型名。
func (r Route) TargetModels() []string {
	out := make([]string, 0, len(r.Targets))
	for _, t := range r.Targets {
		if t.Model != "" {
			out = append(out, t.Model)
		}
	}
	return out
}

// ResolveRoute 按别名查找路由（含派生路由）。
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
	normalizeRoutes(&catalog)
	if err := ValidateCatalog(&catalog); err != nil {
		return nil, err
	}
	return &catalog, nil
}

// normalizeRoutes 归一别名层：
//  1. 目标权重缺省为 100，并按权重降序稳定排序，保证主目标确定；
//  2. 未声明的端点/能力/模态/参数/上下文从主目标库存条目继承；
//  3. 为未显式声明的模型名与模型级 aliases 派生路由，旧目录无需改写即可三层化。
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

	// 派生路由：别名与库存模型同名，或来自模型级 aliases 的兼容声明。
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

// inheritRouteDeclarations 用主目标库存条目补全别名层未声明的字段。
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

	inventory := make(map[string]ModelEntry, len(catalog.Models))
	for _, m := range catalog.Models {
		inventory[m.Name] = m
	}
	// 别名层校验：目标必须存在于库存，别名唯一，声明不能超出目标能力。
	// 声明是子集时允许（别名可以有意识地收窄能力），超集视为配置错误。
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

// subsetProblems 校验 alias 层声明没有超出主目标库存的能力声明。
// 库存侧声明为空表示「未声明」，此时不做限制以兼容旧目录。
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
