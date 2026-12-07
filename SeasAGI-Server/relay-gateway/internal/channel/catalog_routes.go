package channel

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// catalogRouteTarget is one upstream target of an alias in model-catalog.yaml.
type catalogRouteTarget struct {
	Model     string   `yaml:"model"`
	Provider  string   `yaml:"provider"`
	Weight    int      `yaml:"weight"`
	Endpoints []string `yaml:"endpoints"`
}

// catalogRoute is the raw alias-layer declaration from model-catalog.yaml.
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

// ModelRoute is a parsed outward alias: targets sorted by descending weight, with declared fields filled in from the primary target.
// Derived=true means it is auto-derived from an inventory model name or model-level aliases and is not enforced during admission.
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

// PrimaryModel returns the target model name with the highest weight.
func (r ModelRoute) PrimaryModel() string {
	if len(r.Targets) == 0 {
		return ""
	}
	return r.Targets[0].Model
}

// TargetModels returns all target model names in priority order.
func (r ModelRoute) TargetModels() []string {
	out := make([]string, 0, len(r.Targets))
	for _, t := range r.Targets {
		if t.Model != "" {
			out = append(out, t.Model)
		}
	}
	return out
}

// normalizeCatalogRoutes normalizes the alias layer:
//  1. weight defaults to 100 and targets are stably sorted by descending weight;
//  2. undeclared capabilities/modalities/parameters/context are inherited from the primary target's inventory entry;
//  3. routes are derived for model names and model-level aliases that were not declared explicitly, without rewriting old catalogs.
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

// inheritRouteDeclarations fills the alias layer's undeclared fields from the primary target's inventory entry.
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

// SetRoutes replaces the in-memory alias table with the latest catalog.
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

// ResolveRoute looks up a route by alias (derived routes included).
func (s *Store) ResolveRoute(alias string) (ModelRoute, bool) {
	if s == nil || alias == "" {
		return ModelRoute{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.routes[alias]
	return r, ok
}

// RouteTargetModels returns the target model sequence for an alias; undeclared models are returned as-is,
// keeping legacy requests on the "model name is the upstream model name" behavior.
func (s *Store) RouteTargetModels(model string) []string {
	if model == "" {
		return nil
	}
	if r, ok := s.ResolveRoute(model); ok && len(r.Targets) > 0 {
		return r.TargetModels()
	}
	return []string{model}
}

// PrimaryRouteModel returns the primary target model of an explicit alias, or an empty string when undeclared.
func (s *Store) PrimaryRouteModel(model string) string {
	r, ok := s.ResolveRoute(model)
	if !ok || r.Derived {
		return ""
	}
	return r.PrimaryModel()
}

// ListDeclaredRoutes returns the aliases declared explicitly in the catalog (derived routes excluded).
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

// ParseCatalogRoutes parses the alias layer of the catalog YAML, shared by loading and tests.
func ParseCatalogRoutes(data []byte) ([]ModelRoute, error) {
	var cat catalogFile
	if err := yaml.Unmarshal(data, &cat); err != nil {
		return nil, fmt.Errorf("parse catalog yaml: %w", err)
	}
	return normalizeCatalogRoutes(cat), nil
}

// RequestFeatures holds the request features admission needs: input modality and explicit parameters.
type RequestFeatures struct {
	InputModalities []string
	Parameters      []string
}

// AdmissionError means the request exceeded the capabilities declared by the alias.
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

// CheckModelAdmission enforces admission using the catalog's explicit capability declarations:
//   - only explicit aliases are affected; derived routes and undeclared models keep their previous behavior;
//   - an empty declaration means "no restriction", so upgrading an old catalog does not break traffic;
//   - the request is rejected if the endpoint, input modality, or explicit parameters exceed the declaration.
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
