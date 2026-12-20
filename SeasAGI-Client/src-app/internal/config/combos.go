package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

func (s *Service) ensureBuiltinTemplates() {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing := make(map[string]struct{})
	for _, t := range s.config.ComboTemplates {
		existing[t.Name] = struct{}{}
	}

	builtins := []ModelCombo{
		{
			Name:        "gpt-4o-fallback",
			Description: "GPT-4o 主力 + 备用回退，适合生产环境",
			Tags:        []string{"生产", "高可用", "OpenAI"},
			Steps: []ModelComboStep{
				{Model: "gpt-4o"},
				{Model: "gpt-4o-mini"},
			},
			Models:     []string{"gpt-4o", "gpt-4o-mini"},
			Strategy:   "fallback",
			StickyUses: 1,
		},
		{
			Name:        "claude-opus-4-8-fallback",
			Description: "Claude Opus 4.8 主力 + Sonnet 5 回退，企业级智能",
			Tags:        []string{"生产", "企业", "Anthropic", "前沿"},
			Steps: []ModelComboStep{
				{Model: "claude-opus-4-8"},
				{Model: "claude-sonnet-5"},
			},
			Models:     []string{"claude-opus-4-8", "claude-sonnet-5"},
			Strategy:   "fallback",
			StickyUses: 1,
		},
		{
			Name:        "claude-sonnet-round-robin",
			Description: "Claude Sonnet 5 轮询，适合高并发场景",
			Tags:        []string{"生产", "高并发", "Anthropic"},
			Steps: []ModelComboStep{
				{Model: "claude-sonnet-5"},
			},
			Models:     []string{"claude-sonnet-5"},
			Strategy:   "round_robin",
			StickyUses: 3,
		},
		{
			Name:        "fast-cheap-fallback",
			Description: "轻量模型优先，失败回退到更小模型，适合批量任务",
			Tags:        []string{"批量", "低成本"},
			Steps: []ModelComboStep{
				{Model: "gpt-4o-mini"},
				{Model: "gpt-3.5-turbo"},
			},
			Models:     []string{"gpt-4o-mini", "gpt-3.5-turbo"},
			Strategy:   "fallback",
			StickyUses: 1,
		},
	}

	changed := false
	for _, builtin := range builtins {
		if _, ok := existing[builtin.Name]; !ok {
			s.config.ComboTemplates = append(s.config.ComboTemplates, builtin)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
}

// generateComboID creates a unique combo identifier
func generateComboID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// migrateModelCombos migrates existing combos to the unified schema.
// It fills in missing fields (combo_id, logical_name, display_name, status, source, version).
func (s *Service) migrateModelCombos() {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for i := range s.config.ModelCombos {
		c := &s.config.ModelCombos[i]

		// Generate combo_id if missing
		if c.ComboID == "" {
			c.ComboID = generateComboID()
			changed = true
		}

		// Set logical_name from name if empty
		if c.LogicalName == "" && c.Name != "" {
			c.LogicalName = strings.ToLower(strings.ReplaceAll(c.Name, " ", "-"))
			changed = true
		}

		// Set display_name from name if empty
		if c.DisplayName == "" && c.Name != "" {
			c.DisplayName = c.Name
			changed = true
		}

		// Set status to active if empty
		if c.Status == "" {
			c.Status = "active"
			changed = true
		}

		// Set source to local if empty
		if c.Source == "" {
			c.Source = "local"
			changed = true
		}

		// Set version to 1 if 0
		if c.Version == 0 {
			c.Version = 1
			changed = true
		}
	}

	if changed {
		_ = s.saveLocked()
	}
}

func (s *Service) SaveModelCombo(combo ModelCombo) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	combo.Name = strings.TrimSpace(combo.Name)
	if combo.Name == "" {
		return errors.New("combo name is required")
	}
	combo.Description = strings.TrimSpace(combo.Description)
	combo.Tags = normalizeTags(combo.Tags)
	combo.Strategy = strings.TrimSpace(combo.Strategy)
	if combo.Strategy == "" {
		combo.Strategy = "fallback"
	}
	// Legacy spelling stored by older versions: converge to the real
	// strategy instead of rejecting the save.
	if combo.Strategy == "weighted" {
		combo.Strategy = "weighted_round_robin"
	}
	if combo.StickyUses <= 0 {
		combo.StickyUses = 1
	}
	combo.Steps = normalizeComboSteps(combo.Steps)
	// ON-5 (2026-12-18): tier step chains get the same normalization as
	// the main chain — untrimmed channel ids / empty models / duplicates
	// otherwise reach the resolver and fail silently there.
	for name, tier := range combo.Tiers {
		tier.Steps = normalizeComboSteps(tier.Steps)
		combo.Tiers[name] = tier
	}
	if len(combo.Steps) == 0 && len(combo.Models) > 0 {
		models := normalizeModels(combo.Models)
		combo.Steps = make([]ModelComboStep, 0, len(models))
		for _, model := range models {
			combo.Steps = append(combo.Steps, ModelComboStep{Model: model})
		}
	}
	combo.Models = comboModelsWithTiers(combo)
	// ON-4 (2026-12-18): a tiered combo may legitimately keep ALL its
	// steps in the three tiers and leave the main chain empty (the
	// runtime runs it fine) — the blanket "at least one model" rejection
	// made such combos unsavable. validateComboEnums still requires a
	// non-empty tiers map for strategy=tiered.
	if len(combo.Steps) == 0 && !(combo.Strategy == "tiered" && len(combo.Tiers) > 0) {
		return errors.New("combo must contain at least one model")
	}
	if err := validateComboEnums(combo); err != nil {
		return err
	}

	for i := range s.config.ModelCombos {
		if s.config.ModelCombos[i].Name == combo.Name {
			s.config.ModelCombos[i] = combo
			return s.saveLocked()
		}
	}

	s.config.ModelCombos = append(s.config.ModelCombos, combo)
	return s.saveLocked()
}

func (s *Service) DeleteModelCombo(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := s.config.ModelCombos[:0]
	for _, combo := range s.config.ModelCombos {
		if combo.Name != name {
			filtered = append(filtered, combo)
		}
	}
	s.config.ModelCombos = filtered
	return s.saveLocked()
}

var modelTierMap = map[string]int{
	"gpt-5":                    11,
	"gpt-4o":                   10,
	"gpt-4-turbo":              10,
	"gpt-4":                    10,
	"claude-4-opus":            12,
	"claude-4-sonnet":          11,
	"claude-opus-4-20250514":   10,
	"claude-opus-4-8":          12,
	"claude-3-opus":            10,
	"claude-fable-5":           13,
	"claude-sonnet-5":          11,
	"claude-haiku-4-5":         5,
	"o3":                       10,
	"claude-3-5-sonnet":        8,
	"o3-mini":                  9,
	"o1":                       9,
	"o1-mini":                  9,
	"deepseek-v4-pro":          9,
	"glm-5.1":                  9,
	"glm-5.3":                  10,
	"gemini-3.1-pro":           10,
	"gemini-3-flash":           6,
	"claude-sonnet-4-20250514": 8,
	"gemini-2.5-pro":           8,
	"kimi-2.6":                 9,
	"qwen-max":                 8,
	"mistral-large":            8,
	"mistral-medium-3.5":       8,
	"llama-3.1-405b":           8,
	"llama-4-maverick":         8,
	"llama-4-scout":            7,
	"gpt-5-mini":               8,
	"gpt-4o-mini":              5,
	"claude-3-5-haiku":         5,
	"gemini-2.5-flash":         5,
	"deepseek-v4-flash":        7,
	"glm-5":                    8,
	"kimi-2.5":                 8,
	"deepseek-chat":            7, // Deprecated — use deepseek-v4-pro after 2026-07-24
	"deepseek-reasoner":        7, // Deprecated — use deepseek-v4-flash (thinking) after 2026-07-24
	"deepseek-coder":           6,
	"qwen-plus":                7,
	"llama-3.1-70b":            7,
	"gpt-5-nano":               6,
	"gemini-2.0-flash":         7,
	"gemini-1.5-pro":           9,
	"gpt-3.5-turbo":            3,
	"claude-3-haiku":           3,
	"gemini-1.5-flash":         3,
	"minimax-m2.7":             7,
	"minimax-m3":               9,
}

// ModelTier exposes modelTier for other packages (optimizer quality proxy).
func ModelTier(model string) int {
	return modelTier(model)
}

// ModelTierExact reports the tier and whether it came from an exact
// table entry (vs prefix inheritance or the unknown default). ON-7
// (2026-12-18): the optimizer's lightweight-variant discount must only
// apply to inherited tiers — exact ratings like claude-haiku-4-5 or
// o3-mini are deliberate and were being docked a second time.
func ModelTierExact(model string) (int, bool) {
	if tier, ok := modelTierMap[model]; ok {
		return tier, true
	}
	return modelTier(model), false
}

func modelTier(model string) int {
	if tier, ok := modelTierMap[model]; ok {
		return tier
	}
	// Prefix matching must choose the "longest prefix": map iteration order is random, and if the first hit is returned directly,
	// the same model (e.g. gpt-4o-mini-2024-xx) would randomly take a value between gpt-4o(10) and gpt-4o-mini(5),
	// making the intelligence-sorted results unstable.
	best := 5
	bestLen := -1
	for k, v := range modelTierMap {
		if strings.HasPrefix(model, k) && len(k) > bestLen {
			best = v
			bestLen = len(k)
		}
	}
	return best
}

// modelCost returns a single cost signal (USD per 1M output tokens) for the
// given model, from the project-wide master price table
// (pricing/model-prices.yaml) via internal/usage. Unknown models return the
// neutral default 1.0.
func modelCost(model string) float64 {
	if p, ok := usage.LookupPricing(model); ok {
		return p.OutputPriceUSDPer1M()
	}
	return 1.0
}

// ModelCost returns the estimated cost per 1K tokens for the given model.
func ModelCost(model string) float64 {
	return modelCost(model)
}

func (s *Service) ApplyComboSortPreset(comboName string, preset string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	preset = strings.ToLower(strings.TrimSpace(preset))
	if preset != "intelligence" && preset != "speed" && preset != "budget" {
		return fmt.Errorf("unknown sort preset: %s (valid: intelligence, speed, budget)", preset)
	}

	idx := -1
	for i, combo := range s.config.ModelCombos {
		if combo.Name == comboName {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("combo not found: %s", comboName)
	}

	steps := s.config.ModelCombos[idx].Steps
	if len(steps) <= 1 {
		return nil
	}

	switch preset {
	case "intelligence":
		sort.SliceStable(steps, func(i, j int) bool {
			return modelTier(steps[i].Model) > modelTier(steps[j].Model)
		})
	case "speed":
		sort.SliceStable(steps, func(i, j int) bool {
			return modelTier(steps[i].Model) < modelTier(steps[j].Model)
		})
	case "budget":
		sort.SliceStable(steps, func(i, j int) bool {
			return modelCost(steps[i].Model) < modelCost(steps[j].Model)
		})
	}

	s.config.ModelCombos[idx].Steps = steps
	s.config.ModelCombos[idx].Models = comboModelsFromSteps(steps)
	return s.saveLocked()
}

func (s *Service) ListModelCombos() []ModelCombo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]ModelCombo, 0, len(s.config.ModelCombos))
	for _, combo := range s.config.ModelCombos {
		combo = normalizeComboForRead(combo)
		result = append(result, combo)
	}
	return result
}

func (s *Service) GetModelCombo(name string) (ModelCombo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, combo := range s.config.ModelCombos {
		if combo.Name == name || (combo.LogicalName != "" && combo.LogicalName == name) || (combo.ComboID != "" && combo.ComboID == name) {
			combo = normalizeComboForRead(combo)
			return combo, true
		}
	}
	return ModelCombo{}, false
}

// GetModelComboForRuntime resolves a combo for request routing. Archived
// combos stay listed and editable but never serve traffic.
func (s *Service) GetModelComboForRuntime(name string) (ModelCombo, bool) {
	combo, ok := s.GetModelCombo(name)
	if !ok {
		return ModelCombo{}, false
	}
	if combo.Status == "archived" {
		return ModelCombo{}, false
	}
	return combo, true
}

// IsFreeChannel reports whether a channel is a free channel: a Token Market
// free channel materialized locally, or an enterprise free channel.
func IsFreeChannel(ch Channel) bool {
	if ch.ProviderSpecificConfig != nil && ch.ProviderSpecificConfig["free_source"] == "token_market" {
		return true
	}
	return ch.Source == "free" || strings.HasPrefix(ch.ChannelID, "free-")
}

// ChannelCostFor returns the effective per-1M-output-token cost signal used
// for channel ordering: free channels cost 0, an explicit per-channel price
// wins next, otherwise the model-level price applies.
func ChannelCostFor(ch Channel, model string) float64 {
	if IsFreeChannel(ch) {
		return 0
	}
	if ch.PricePerMTokens > 0 {
		return ch.PricePerMTokens
	}
	return modelCost(model)
}

var validComboStrategies = map[string]bool{
	"fallback": true, "round_robin": true, "weighted_round_robin": true,
	"fill_first": true, "priority": true, "fusion": true, "tiered": true,
}

var validQuickStrategies = map[string]bool{
	"quality_first": true, "cost_first": true, "balanced": true,
	"stable_first": true, "speed_first": true, "tools_first": true,
	"quality-first": true, "cost-first": true, "stable-first": true,
	"speed-first": true, "tools-first": true, "stability-first": true,
}

var validSelectionPolicies = map[string]bool{
	"": true, "stability": true, "cost": true, "latency": true, "throughput": true, "free_first": true,
}

var validStepRoles = map[string]bool{
	"": true, "primary": true, "backup": true, "last_resort": true,
}

var validComboStatuses = map[string]bool{
	"": true, "draft": true, "active": true, "archived": true,
}

var validComboTiers = map[string]bool{
	"simple": true, "medium": true, "complex": true,
}

// validateComboEnums rejects strategy / policy / role / status values the
// runtime does not understand, instead of silently treating them as
// fallback. It also enforces the combo_constraints a quick strategy carries
// (allowed strategies, step-count bounds) at save time.
func validateComboEnums(combo ModelCombo) error {
	if !validComboStrategies[combo.Strategy] {
		return fmt.Errorf("unknown combo strategy: %s", combo.Strategy)
	}
	if qs := strings.TrimSpace(combo.QuickStrategy); qs != "" && !validQuickStrategies[qs] {
		return fmt.Errorf("unknown quick strategy: %s", qs)
	}
	if !validComboStatuses[combo.Status] {
		return fmt.Errorf("unknown combo status: %s", combo.Status)
	}
	validateSteps := func(steps []ModelComboStep) error {
		for _, step := range steps {
			if !validSelectionPolicies[step.SelectionPolicy] {
				return fmt.Errorf("unknown selection policy: %s", step.SelectionPolicy)
			}
			if !validStepRoles[step.StepRole] {
				return fmt.Errorf("unknown step role: %s", step.StepRole)
			}
		}
		return nil
	}
	if err := validateSteps(combo.Steps); err != nil {
		return err
	}
	for tierName, tier := range combo.Tiers {
		if !validComboTiers[tierName] {
			return fmt.Errorf("unknown combo tier: %s (valid: simple, medium, complex)", tierName)
		}
		if err := validateSteps(tier.Steps); err != nil {
			return err
		}
	}
	if combo.Strategy == "tiered" && len(combo.Tiers) == 0 {
		return errors.New("tiered combo requires at least one tier in tiers")
	}
	if combo.TaskProfile != nil {
		if raw, ok := combo.TaskProfile["combo_constraints"].(map[string]any); ok {
			if allowed, ok := raw["allowed_strategies"].([]any); ok && len(allowed) > 0 {
				found := false
				for _, a := range allowed {
					if s, ok := a.(string); ok && s == combo.Strategy {
						found = true
					}
				}
				if !found {
					return fmt.Errorf("strategy %s is not in the quick strategy's allowed_strategies", combo.Strategy)
				}
			}
			if minSteps, ok := raw["min_steps"].(float64); ok && int(minSteps) > 0 && len(combo.Steps) < int(minSteps) {
				return fmt.Errorf("combo has %d steps, quick strategy requires at least %d", len(combo.Steps), int(minSteps))
			}
			if maxSteps, ok := raw["max_steps"].(float64); ok && int(maxSteps) > 0 && len(combo.Steps) > int(maxSteps) {
				return fmt.Errorf("combo has %d steps, quick strategy allows at most %d", len(combo.Steps), int(maxSteps))
			}
		}
	}
	return nil
}

// FindComboByModel finds a combo that contains the given model in its steps
func (s *Service) FindComboByModel(model string) *ModelCombo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for i := range s.config.ModelCombos {
		for _, step := range s.config.ModelCombos[i].Steps {
			if step.Model == model {
				c := s.config.ModelCombos[i]
				c = normalizeComboForRead(c)
				return &c
			}
		}
		for _, m := range s.config.ModelCombos[i].Models {
			if m == model {
				c := s.config.ModelCombos[i]
				c = normalizeComboForRead(c)
				return &c
			}
		}
	}
	return nil
}

func (s *Service) SaveComboTemplate(template ModelCombo) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	template.Name = strings.TrimSpace(template.Name)
	if template.Name == "" {
		return errors.New("template name is required")
	}
	template.Description = strings.TrimSpace(template.Description)
	template.Tags = normalizeTags(template.Tags)
	template.Strategy = strings.TrimSpace(template.Strategy)
	if template.Strategy == "" {
		template.Strategy = "fallback"
	}
	if template.StickyUses <= 0 {
		template.StickyUses = 1
	}
	template.Steps = normalizeComboSteps(template.Steps)
	if len(template.Steps) == 0 && len(template.Models) > 0 {
		models := normalizeModels(template.Models)
		template.Steps = make([]ModelComboStep, 0, len(models))
		for _, model := range models {
			template.Steps = append(template.Steps, ModelComboStep{Model: model})
		}
	}
	template.Models = comboModelsFromSteps(template.Steps)
	if len(template.Steps) == 0 {
		return errors.New("template must contain at least one step")
	}

	for i := range s.config.ComboTemplates {
		if s.config.ComboTemplates[i].Name == template.Name {
			s.config.ComboTemplates[i] = template
			return s.saveLocked()
		}
	}

	s.config.ComboTemplates = append(s.config.ComboTemplates, template)
	return s.saveLocked()
}

func (s *Service) DeleteComboTemplate(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := s.config.ComboTemplates[:0]
	for _, template := range s.config.ComboTemplates {
		if template.Name != name {
			filtered = append(filtered, template)
		}
	}
	s.config.ComboTemplates = filtered
	return s.saveLocked()
}

func (s *Service) RenameComboTemplate(oldName, newName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" || newName == "" {
		return errors.New("template names are required")
	}
	for i := range s.config.ComboTemplates {
		if s.config.ComboTemplates[i].Name == oldName {
			s.config.ComboTemplates[i].Name = newName
			return s.saveLocked()
		}
	}
	return errors.New("template not found")
}

func (s *Service) ListComboTemplates() []ModelCombo {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]ModelCombo, 0, len(s.config.ComboTemplates))
	for _, template := range s.config.ComboTemplates {
		result = append(result, normalizeComboForRead(template))
	}
	return result
}

func normalizeComboSteps(steps []ModelComboStep) []ModelComboStep {
	result := make([]ModelComboStep, 0, len(steps))
	seen := map[string]struct{}{}
	for _, step := range steps {
		step.ChannelID = strings.TrimSpace(step.ChannelID)
		step.Model = strings.TrimSpace(step.Model)
		if step.Model == "" {
			continue
		}
		key := step.ChannelID + "::" + step.Model
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, step)
	}
	return result
}

func comboModelsFromSteps(steps []ModelComboStep) []string {
	models := make([]string, 0, len(steps))
	for _, step := range steps {
		if step.Model != "" {
			models = append(models, step.Model)
		}
	}
	return models
}

func normalizeComboForRead(combo ModelCombo) ModelCombo {
	combo.Steps = normalizeComboSteps(combo.Steps)
	for name, tier := range combo.Tiers {
		tier.Steps = normalizeComboSteps(tier.Steps)
		combo.Tiers[name] = tier
	}
	combo.Description = strings.TrimSpace(combo.Description)
	combo.Tags = normalizeTags(combo.Tags)
	if len(combo.Steps) == 0 && len(combo.Models) > 0 {
		models := normalizeModels(combo.Models)
		for _, model := range models {
			combo.Steps = append(combo.Steps, ModelComboStep{Model: model})
		}
	}
	combo.Models = comboModelsWithTiers(combo)
	return combo
}

// comboModelsWithTiers returns the combo's model list: main-chain models
// first, then any models that only appear in tier chains (ON-4 — a
// tier-only model must still be findable via the combo's model list).
func comboModelsWithTiers(combo ModelCombo) []string {
	models := comboModelsFromSteps(combo.Steps)
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		seen[m] = true
	}
	for _, tierName := range []string{"simple", "medium", "complex"} {
		tier, ok := combo.Tiers[tierName]
		if !ok {
			continue
		}
		for _, step := range tier.Steps {
			if step.Model != "" && !seen[step.Model] {
				seen[step.Model] = true
				models = append(models, step.Model)
			}
		}
	}
	return models
}

func normalizeTags(tags []string) []string {
	result := make([]string, 0, len(tags))
	seen := map[string]struct{}{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		result = append(result, tag)
	}
	return result
}
