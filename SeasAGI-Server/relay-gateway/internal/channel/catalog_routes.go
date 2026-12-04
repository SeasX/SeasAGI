package channel

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// catalogRouteTarget 是 model-catalog.yaml 中别名的一个上游目标。
type catalogRouteTarget struct {
	Model     string   `yaml:"model"`
	Provider  string   `yaml:"provider"`
	Weight    int      `yaml:"weight"`
	Endpoints []string `yaml:"endpoints"`
}

// catalogRoute 是 model-catalog.yaml 的别名层原始声明。
type catalogRoute struct {
	Alias               string               `yaml:"alias"`
	DisplayName         string               `yaml:"display_name"`
	Description         string               `yaml:"description"`
	Category            string               `yaml:"category"`
	Endpoints           []string             `yaml:"endpoints"`
	Capabilities        []string             `yaml:"capabilities"`
	InputModalities     []string             `yaml:"input_modalities"`
	OutputModalities    []string             `yaml:"output_modalities"`
	SupportedParameters []string             `yaml:"supported_parameters"`
	ContextWindow       int64                `yaml:"context_window"`
	MaxOutputTokens     int64                `yaml:"max_output_tokens"`
	Targets             []catalogRouteTarget `yaml:"targets"`
}

// ModelRoute 是解析后的对外别名：目标按权重降序排列，声明字段已从主目标继承补全。
// Derived=true 表示由库存模型名/模型级 aliases 自动派生，不参与准入强制。
type ModelRoute struct {
	Alias               string
	DisplayName         string
	Description         string
	Category            string
	Endpoints           []string
	Capabilities        []string
	InputModalities     []string
	OutputModalities    []string
	SupportedParameters []string
	ContextWindow       int64
	MaxOutputTokens     int64
	Targets             []catalogRouteTarget
	Derived             bool
}

// PrimaryModel 返回权重最高的目标模型名。
func (r ModelRoute) PrimaryModel() string {
	if len(r.Targets) == 0 {
		return ""
	}
	return r.Targets[0].Model
}

// TargetModels 按优先级返回全部目标模型名。
func (r ModelRoute) TargetModels() []string {
	out := make([]string, 0, len(r.Targets))
	for _, t := range r.Targets {
		if t.Model != "" {
			out = append(out, t.Model)
		}
	}
	return out
}

// normalizeCatalogRoutes 归一别名层：
//  1. 权重缺省 100 并按降序稳定排序；
//  2. 未声明的能力/模态/参数/上下文从主目标库存条目继承；
//  3. 为未显式声明的模型名与模型级 aliases 派生路由，旧目录无需改写。
func normalizeCatalogRoutes(cat catalogFile) []ModelRoute {
	inventory := make(map[string]catalogModel, len(cat.Models))
	for _, m := range cat.Models {
		inventory[m.Name] = m
	}

	routes := make([]ModelRoute, 0, len(cat.Models)+len(cat.Routes))
	declared := make(map[string]bool, len(cat.Routes))
	for _, raw := range cat.Routes {
		route := ModelRoute{
			Alias:               strings.TrimSpace(raw.Alias),
			DisplayName:         raw.DisplayName,
			Description:         raw.Description,
			Category:            raw.Category,
			Endpoints:           raw.Endpoints,
			Capabilities:        raw.Capabilities,
			InputModalities:     raw.InputModalities,
			OutputModalities:    raw.OutputModalities,
			SupportedParameters: raw.SupportedParameters,
			ContextWindow:       raw.ContextWindow,
			MaxOutputTokens:     raw.MaxOutputTokens,
		}
		for _, t := range raw.Targets {
			target := t
			target.Model = strings.TrimSpace(target.Model)
			target.Provider = strings.TrimSpace(target.Provider)
			if target.Weight <= 0 {
				target.Weight = 100
			}
			if target.Provider == "" {
				target.Provider = inventory[target.Model].Provider
			}
			route.Targets = append(route.Targets, target)
		}
		sort.SliceStable(route.Targets, func(i, j int) bool {
			return route.Targets[i].Weight > route.Targets[j].Weight
		})
		inheritRouteDeclarations(&route, inventory[route.PrimaryModel()])
		routes = append(routes, route)
		declared[route.Alias] = true
	}

	for _, m := range cat.Models {
		names := append([]string{m.Name}, m.Aliases...)
		for _, name := range names {
			if name == "" || declared[name] {
				continue
			}
			route := ModelRoute{
				Alias:       name,
				DisplayName: m.DisplayName,
				Description: m.Description,
				Category:    m.Category,
				Targets: []catalogRouteTarget{{
					Model:     m.Name,
					Provider:  m.Provider,
					Weight:    100,
					Endpoints: append([]string{}, m.normalizedEndpoints()...),
				}},
				Derived: true,
			}
			inheritRouteDeclarations(&route, m)
			routes = append(routes, route)
			declared[name] = true
		}
	}
	return routes
}

// inheritRouteDeclarations 用主目标库存条目补全别名层未声明的字段。
func inheritRouteDeclarations(r *ModelRoute, m catalogModel) {
	r.Endpoints = nonNil(r.Endpoints)
	r.Capabilities = nonNil(r.Capabilities)
	r.InputModalities = nonNil(r.InputModalities)
	r.OutputModalities = nonNil(r.OutputModalities)
	r.SupportedParameters = nonNil(r.SupportedParameters)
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
		r.Endpoints = append([]string{}, m.normalizedEndpoints()...)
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

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// SetRoutes 用最新目录替换内存中的别名表。
func (s *Store) SetRoutes(routes []ModelRoute) {
	index := make(map[string]ModelRoute, len(routes))
	for _, r := range routes {
		if r.Alias != "" {
			index[r.Alias] = r
		}
	}
	s.mu.Lock()
	s.routes = index
	s.mu.Unlock()
}

// ResolveRoute 按别名查找路由（含派生路由）。
func (s *Store) ResolveRoute(alias string) (ModelRoute, bool) {
	if s == nil || alias == "" {
		return ModelRoute{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.routes[alias]
	return r, ok
}

// RouteTargetModels 返回别名的目标模型序列；未声明的模型原样返回，
// 让 legacy 请求保持「模型名即上游模型名」的行为。
func (s *Store) RouteTargetModels(model string) []string {
	if model == "" {
		return nil
	}
	if r, ok := s.ResolveRoute(model); ok && len(r.Targets) > 0 {
		return r.TargetModels()
	}
	return []string{model}
}

// PrimaryRouteModel 返回显式别名的主目标模型；未声明时返回空串。
func (s *Store) PrimaryRouteModel(model string) string {
	r, ok := s.ResolveRoute(model)
	if !ok || r.Derived {
		return ""
	}
	return r.PrimaryModel()
}

// ListDeclaredRoutes 返回目录中显式声明的别名（不含派生路由）。
func (s *Store) ListDeclaredRoutes() []ModelRoute {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	out := make([]ModelRoute, 0, len(s.routes))
	for _, r := range s.routes {
		if !r.Derived {
			out = append(out, r)
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Alias < out[j].Alias })
	return out
}

// ParseCatalogRoutes 解析目录 YAML 的别名层，供加载与测试复用。
func ParseCatalogRoutes(data []byte) ([]ModelRoute, error) {
	var cat catalogFile
	if err := yaml.Unmarshal(data, &cat); err != nil {
		return nil, fmt.Errorf("parse catalog yaml: %w", err)
	}
	return normalizeCatalogRoutes(cat), nil
}

// RequestFeatures 是准入检查需要的请求特征：输入模态与显式参数。
type RequestFeatures struct {
	InputModalities []string
	Parameters      []string
}

// AdmissionError 表示请求超出了别名声明的能力范围。
type AdmissionError struct {
	Alias   string
	Field   string
	Value   string
	Allowed []string
}

func (e *AdmissionError) Error() string {
	if len(e.Allowed) == 0 {
		return fmt.Sprintf("model %q does not support %s %q", e.Alias, e.Field, e.Value)
	}
	return fmt.Sprintf("model %q does not support %s %q (allowed: %s)",
		e.Alias, e.Field, e.Value, strings.Join(e.Allowed, ", "))
}

// CheckModelAdmission 用目录中的显式能力声明做准入：
//   - 只在显式别名上生效，派生路由与未声明模型保持原行为；
//   - 声明为空表示「不限制」，避免旧目录升级后误伤流量；
//   - 末端点、输入模态、显式参数任一超出声明即拒绝。
func (s *Store) CheckModelAdmission(model, endpoint string, features RequestFeatures) error {
	r, ok := s.ResolveRoute(model)
	if !ok || r.Derived {
		return nil
	}
	if endpoint != "" && len(r.Endpoints) > 0 && !containsString(r.Endpoints, endpoint) {
		return &AdmissionError{Alias: model, Field: "endpoint", Value: endpoint, Allowed: r.Endpoints}
	}
	if len(r.InputModalities) > 0 {
		for _, m := range features.InputModalities {
			if !containsString(r.InputModalities, m) {
				return &AdmissionError{Alias: model, Field: "input modality", Value: m, Allowed: r.InputModalities}
			}
		}
	}
	if len(r.SupportedParameters) > 0 {
		for _, p := range features.Parameters {
			if !containsString(r.SupportedParameters, p) {
				return &AdmissionError{Alias: model, Field: "parameter", Value: p, Allowed: r.SupportedParameters}
			}
		}
	}
	return nil
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
