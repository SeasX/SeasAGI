package routing

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

type RoutingError struct {
	Type    string
	Message string
}

func (e *RoutingError) Error() string {
	return e.Message
}

type Resolver struct {
	mu           sync.Mutex
	state        map[string]rotationState
	sessions     map[string]sessionEntry
	tierSessions map[string]sessionEntry
	configSvc    *config.Service
	wrrState     *smoothWRRState
	fillFirst    *fillFirstState
}

type PlanStep struct {
	Channel       config.Channel
	UpstreamModel string
	StepRole      string `json:"step_role,omitempty"` // primary / backup / last_resort
}

type rotationState struct {
	Index int
	Count int
}

type sessionEntry struct {
	Step      PlanStep
	ExpiresAt time.Time
}

const sessionTTL = 30 * time.Minute

// cleanupInterval is the session cleanup period. It is declared as a variable so tests can inject a shorter period;
// the default value matches the former constant, keeping external behavior unchanged.
var cleanupInterval = 10 * time.Minute

func NewResolver(configSvc *config.Service) *Resolver {
	r := &Resolver{
		state:        map[string]rotationState{},
		sessions:     map[string]sessionEntry{},
		tierSessions: map[string]sessionEntry{},
		configSvc:    configSvc,
		wrrState:     newSmoothWRRState(),
		fillFirst:    newFillFirstState(),
	}
	go r.cleanupLoop()
	return r
}

func (r *Resolver) cleanupLoop() {
	ticker := time.NewTicker(cleanupInterval)
	for range ticker.C {
		r.mu.Lock()
		now := time.Now()
		for key, entry := range r.sessions {
			if now.After(entry.ExpiresAt) {
				delete(r.sessions, key)
			}
		}
		// ON-6 (2026-12-18): tier locks live in their own map and were
		// never swept — a long-running desktop client accumulated one
		// entry per session x tiered combo forever.
		for key, entry := range r.tierSessions {
			if now.After(entry.ExpiresAt) {
				delete(r.tierSessions, key)
			}
		}
		r.mu.Unlock()
	}
}

func (r *Resolver) GetSessionKey(messages []map[string]any) string {
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role == "user" {
			content, _ := msg["content"].(string)
			if content == "" {
				if arr, ok := msg["content"].([]any); ok && len(arr) > 0 {
					if first, ok := arr[0].(map[string]any); ok {
						content, _ = first["text"].(string)
					}
				}
			}
			if content != "" {
				h := sha1.Sum([]byte(content))
				return fmt.Sprintf("%x", h[:8])
			}
			break
		}
	}
	return ""
}

func (r *Resolver) RecordSessionStep(sessionKey string, step PlanStep) {
	if sessionKey == "" {
		return
	}
	r.mu.Lock()
	r.sessions[sessionKey] = sessionEntry{
		Step:      step,
		ExpiresAt: time.Now().Add(sessionTTL),
	}
	r.mu.Unlock()
}

func (r *Resolver) GetSessionStep(sessionKey string) (PlanStep, bool) {
	if sessionKey == "" {
		return PlanStep{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, exists := r.sessions[sessionKey]
	if !exists || time.Now().After(entry.ExpiresAt) {
		if exists {
			delete(r.sessions, sessionKey)
		}
		return PlanStep{}, false
	}
	return entry.Step, true
}

func (r *Resolver) ReorderBySession(candidates []PlanStep, sessionKey string) []PlanStep {
	if sessionKey == "" || len(candidates) <= 1 {
		return candidates
	}

	lastStep, exists := r.GetSessionStep(sessionKey)
	if !exists {
		return candidates
	}

	preferredIdx := -1
	for i, step := range candidates {
		if step.Channel.ChannelID == lastStep.Channel.ChannelID &&
			step.UpstreamModel == lastStep.UpstreamModel {
			preferredIdx = i
			break
		}
	}

	if preferredIdx <= 0 {
		return candidates
	}

	ordered := make([]PlanStep, 0, len(candidates))
	ordered = append(ordered, candidates[preferredIdx])
	ordered = append(ordered, candidates[:preferredIdx]...)
	ordered = append(ordered, candidates[preferredIdx+1:]...)
	return ordered
}

// ResolveChatPlan resolves a model (or combo) into an ordered list of PlanSteps.
// taskType indicates the type of request: "chat", "tools", "json", "long_context".
// intent carries the scenario-aware intent (v0.2.0); nil disables intent routing.
// ResolveBoundPlan pins the original route using the Responses continuation binding (P1-5).
// It returns an error when the channel is unavailable; the caller decides whether to reject or fall back; here we reject to avoid mixing up contexts.
func (r *Resolver) ResolveBoundPlan(channelID, upstreamModel string) ([]PlanStep, error) {
	channelID = strings.TrimSpace(channelID)
	channel, ok := r.lookupChannel(channelID)
	if !ok || !channel.Enabled {
		return nil, &RoutingError{Type: "routing_error", Message: "bound channel is unavailable"}
	}
	model := strings.TrimSpace(upstreamModel)
	if model == "" {
		model = r.configSvc.GetConfig().DefaultModel
	}
	return []PlanStep{{Channel: channel, UpstreamModel: model, StepRole: "primary"}}, nil
}

func (r *Resolver) ResolveChatPlan(model string, taskType string, intent *IntentContext) (string, []PlanStep, error) {
	if combo, ok := r.configSvc.GetModelComboForRuntime(model); ok {
		sourceSteps := combo.Steps
		strategy := combo.Strategy
		if strategy == "tiered" {
			// Tiered combos execute the selected tier's chain with plain
			// fallback semantics; the tier comes from the request's
			// complexity classification, locked per session.
			sourceSteps = r.tierStepsFor(combo, intent)
			strategy = "fallback"
		}
		steps := r.resolveSteps(sourceSteps)
		if len(steps) == 0 {
			return combo.Name, nil, &RoutingError{Type: "routing_error", Message: fmt.Sprintf("combo %q has no available routes", combo.Name)}
		}

		if strategy == "" {
			strategy = r.configSvc.GetConfig().RoutingStrategy
		}

		// Apply task-type-specific sorting
		steps = r.sortByTaskType(steps, taskType)
		steps, intentErr := r.applyIntentRouting(steps, intent, combo.QuickStrategy)
		if intentErr != nil {
			return combo.Name, nil, intentErr
		}
		steps = degradeSlowChannels(steps)

		// Apply routing strategy
		switch strategy {
		case "round_robin":
			if len(steps) <= 1 {
				return combo.Name, steps, nil
			}
			return combo.Name, r.rotateSteps(combo.Name, steps, combo.StickyUses), nil
		case "weighted_round_robin":
			if len(steps) <= 1 {
				return combo.Name, steps, nil
			}
			return combo.Name, r.wrrState.reorderForWRR(combo.Name, steps), nil
		case "fill_first":
			if len(steps) <= 1 {
				return combo.Name, steps, nil
			}
			return combo.Name, r.fillFirst.reorder(combo.Name, steps), nil
		case "priority":
			if len(steps) <= 1 {
				return combo.Name, steps, nil
			}
			return combo.Name, r.reorderWithPriorityBuckets(combo.Name, steps, r.wrrState), nil
		default: // fallback or unknown
			return combo.Name, steps, nil
		}
	}

	candidates, normalizedModel := r.configSvc.ResolveChannelsForModel(model)
	if len(candidates) == 0 {
		if normalizedModel == "" {
			return "", nil, &RoutingError{Type: "routing_error", Message: "no enabled channel configured"}
		}
		return normalizedModel, nil, &RoutingError{Type: "routing_error", Message: fmt.Sprintf("no enabled channel can serve model %q", normalizedModel)}
	}

	steps := make([]PlanStep, 0, len(candidates))
	for _, candidate := range candidates {
		steps = append(steps, PlanStep{
			Channel:       candidate,
			UpstreamModel: normalizedModel,
		})
	}

	// Apply task-type-specific sorting for non-combo paths
	steps = r.sortByTaskType(steps, taskType)
	steps, intentErr := r.applyIntentRouting(steps, intent, "")
	if intentErr != nil {
		return normalizedModel, nil, intentErr
	}
	steps = degradeSlowChannels(steps)

	cfg := r.configSvc.GetConfig()
	strategy := cfg.RoutingStrategy
	if strategy == "" {
		strategy = "fallback"
	}

	switch strategy {
	case "round_robin":
		if len(steps) <= 1 {
			return normalizedModel, steps, nil
		}
		return normalizedModel, r.rotateSteps(normalizedModel, steps, cfg.StickyChannelUse), nil
	case "weighted_round_robin":
		if len(steps) <= 1 {
			return normalizedModel, steps, nil
		}
		return normalizedModel, r.wrrState.reorderForWRR(normalizedModel, steps), nil
	case "fill_first":
		if len(steps) <= 1 {
			return normalizedModel, steps, nil
		}
		return normalizedModel, r.fillFirst.reorder(normalizedModel, steps), nil
	case "priority":
		if len(steps) <= 1 {
			return normalizedModel, steps, nil
		}
		return normalizedModel, r.reorderWithPriorityBuckets(normalizedModel, steps, r.wrrState), nil
	default: // fallback or unknown
		return normalizedModel, steps, nil
	}
}

func (r *Resolver) resolveComboSteps(combo config.ModelCombo) []PlanStep {
	return r.resolveSteps(combo.Steps)
}

// tierStepsFor picks the step chain for a tiered combo: the locked session
// tier wins, then this request's classification; an unconfigured tier falls
// back to the next higher tier, then to the combo's default steps. An
// abstained classification (or no intent) uses the default steps and locks
// nothing.
func (r *Resolver) tierStepsFor(combo config.ModelCombo, intent *IntentContext) []config.ModelComboStep {
	if len(combo.Tiers) == 0 {
		return combo.Steps
	}
	tier := ""
	if intent != nil {
		if intent.SessionKey != "" {
			tier = r.lockedTier(intent.SessionKey, combo.Name)
		}
		if tier == "" && intent.Complexity != "" {
			tier = intent.Complexity
			if intent.SessionKey != "" {
				r.lockTier(intent.SessionKey, combo.Name, tier)
			}
		}
	}
	if tier == "" {
		return combo.Steps
	}
	for _, candidate := range tierFallbackChain(tier) {
		if t, ok := combo.Tiers[candidate]; ok && len(t.Steps) > 0 {
			return t.Steps
		}
	}
	return combo.Steps
}

func tierFallbackChain(tier string) []string {
	switch tier {
	case ComplexitySimple:
		return []string{ComplexitySimple, ComplexityMedium, ComplexityComplex}
	case ComplexityMedium:
		return []string{ComplexityMedium, ComplexityComplex}
	default:
		return []string{ComplexityComplex}
	}
}

func (r *Resolver) lockedTier(sessionKey, comboName string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.tierSessions[sessionKey+"|"+comboName]
	if !ok {
		return ""
	}
	if time.Now().After(entry.ExpiresAt) {
		delete(r.tierSessions, sessionKey+"|"+comboName)
		return ""
	}
	return entry.Step.StepRole // tier name is carried in StepRole of the marker entry
}

func (r *Resolver) lockTier(sessionKey, comboName, tier string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tierSessions[sessionKey+"|"+comboName] = sessionEntry{
		Step:      PlanStep{StepRole: tier},
		ExpiresAt: time.Now().Add(sessionTTL),
	}
}

// ForgetTierSession drops a session's locked tier for a combo. The gateway
// calls it when the user (or an MITM rule) explicitly picks the route —
// manual choice always wins over the classifier.
func (r *Resolver) ForgetTierSession(sessionKey, comboName string) {
	if sessionKey == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tierSessions, sessionKey+"|"+comboName)
}

func (r *Resolver) resolveSteps(comboSteps []config.ModelComboStep) []PlanStep {
	steps := make([]PlanStep, 0, len(comboSteps))
	for i, comboStep := range comboSteps {
		role := comboStep.StepRole
		if role == "" {
			switch i {
			case 0:
				role = "primary"
			case len(comboSteps) - 1:
				role = "last_resort"
			default:
				role = "backup"
			}
		}

		// Expand step-internal candidates from providers[] or channels[]
		candidates := r.expandStepCandidates(comboStep)
		if len(candidates) == 0 && comboStep.ChannelID == "" && len(comboStep.Providers) == 0 &&
			len(comboStep.Channels) == 0 && comboStep.SelectionPolicy != "" && comboStep.Model != "" {
			// A model-only step carrying a selection policy means "this
			// model, on any of its channels, ordered by the policy" —
			// expand to every serving channel instead of just the first.
			candidates = r.expandAllChannelsForModel(comboStep.Model)
		}
		if len(candidates) == 0 {
			// Fall back to single-channel resolution
			_ = r.appendSingleChannelStep(&steps, comboStep, role)
			continue
		}

		// Apply selection policy to order candidates within this step
		candidates = r.sortCandidatesByPolicy(candidates, comboStep.SelectionPolicy)

		// Add all expanded candidates as individual PlanSteps, each tagged with step index
		for _, candidate := range candidates {
			step := PlanStep{
				Channel:       candidate.channel,
				UpstreamModel: candidate.model,
				StepRole:      role,
			}
			steps = append(steps, step)
		}
	}
	return steps
}

type expandedCandidate struct {
	channel config.Channel
	model   string
}

// expandStepCandidates expands a step's providers[] or channels[] into concrete candidates
func (r *Resolver) expandStepCandidates(step config.ModelComboStep) []expandedCandidate {
	if len(step.Providers) > 0 {
		candidates := make([]expandedCandidate, 0, len(step.Providers))
		for _, provider := range step.Providers {
			ch, ok := r.lookupChannel(provider.ChannelID)
			if !ok || !ch.Enabled {
				continue
			}
			model := provider.Model
			if model == "" {
				model = step.Model
			}
			candidates = append(candidates, expandedCandidate{
				channel: ch,
				model:   model,
			})
		}
		// Sort by provider priority (lower number = higher priority)
		if len(candidates) > 1 {
			priorityMap := make(map[string]int, len(step.Providers))
			for _, p := range step.Providers {
				priorityMap[p.ChannelID+"\x00"+p.Model] = p.Priority
			}
			// Only sort if priorities are set
			hasPriority := false
			for _, p := range step.Providers {
				if p.Priority != 0 {
					hasPriority = true
					break
				}
			}
			if hasPriority {
				sorted := make([]expandedCandidate, len(candidates))
				copy(sorted, candidates)
				for i := 0; i < len(sorted); i++ {
					for j := i + 1; j < len(sorted); j++ {
						pi := priorityMap[sorted[i].channel.ChannelID+"\x00"+sorted[i].model]
						pj := priorityMap[sorted[j].channel.ChannelID+"\x00"+sorted[j].model]
						if pi > pj {
							sorted[i], sorted[j] = sorted[j], sorted[i]
						}
					}
				}
				candidates = sorted
			}
		}
		if len(candidates) == 0 && step.AllowCrossProviderFallback {
			return r.tryCrossProviderFallback(step.Model)
		}
		return candidates
	}

	if len(step.Channels) > 0 {
		candidates := make([]expandedCandidate, 0, len(step.Channels))
		for _, channelID := range step.Channels {
			ch, ok := r.lookupChannel(channelID)
			if !ok || !ch.Enabled {
				continue
			}
			// Use the channel's model or the step model
			model := step.Model
			if model == "" && len(ch.Models) > 0 {
				model = ch.Models[0]
			}
			candidates = append(candidates, expandedCandidate{
				channel: ch,
				model:   model,
			})
		}
		if len(candidates) == 0 && step.AllowCrossProviderFallback {
			return r.tryCrossProviderFallback(step.Model)
		}
		return candidates
	}

	return nil
}

// expandAllChannelsForModel expands a model-only step to every enabled
// channel that can serve the model.
func (r *Resolver) expandAllChannelsForModel(model string) []expandedCandidate {
	channels, normalized := r.configSvc.ResolveChannelsForModel(model)
	if len(channels) == 0 {
		return nil
	}
	candidates := make([]expandedCandidate, 0, len(channels))
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		candidates = append(candidates, expandedCandidate{channel: ch, model: normalized})
	}
	return candidates
}

// tryCrossProviderFallback searches the global channel pool for channels supporting the given model.
// This is used when a step's explicit providers/channels are all unavailable and cross-provider fallback is enabled.
func (r *Resolver) tryCrossProviderFallback(model string) []expandedCandidate {
	if model == "" {
		return nil
	}
	channels, _ := r.configSvc.ResolveChannelsForModel(model)
	if len(channels) == 0 {
		return nil
	}
	candidates := make([]expandedCandidate, 0, len(channels))
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		candidates = append(candidates, expandedCandidate{
			channel: ch,
			model:   model,
		})
	}
	return candidates
}

// sortCandidatesByPolicy reorders candidates within a combo step by the step's selection policy.
//   - stability:  healthy channels first, then unknown, unhealthy last
//   - cost:       cheapest model first, by real $/1M output price (config.ModelCost)
//   - latency:    fastest first, by measured P95 latency (fallback to model/channel heuristic)
//   - throughput: platform channels first
//
// The ordering must be deterministic: break ties by ChannelID, so the order does not drift from request to request.
func (r *Resolver) sortCandidatesByPolicy(candidates []expandedCandidate, policy string) []expandedCandidate {
	if len(candidates) <= 1 || policy == "" {
		return candidates
	}

	sorted := make([]expandedCandidate, len(candidates))
	copy(sorted, candidates)

	switch policy {
	case "stability":
		sort.SliceStable(sorted, func(i, j int) bool {
			hi, hj := healthScore(sorted[i].channel.HealthStatus), healthScore(sorted[j].channel.HealthStatus)
			if hi != hj {
				return hi > hj
			}
			return sorted[i].channel.ChannelID < sorted[j].channel.ChannelID
		})
	case "cost":
		// Sort by effective channel cost ascending (cheapest first): free
		// channels cost 0, an explicit per-channel price wins next, and the
		// model-level price is the fallback — so two channels serving the
		// same model can finally be ordered cheaper-first.
		sort.SliceStable(sorted, func(i, j int) bool {
			ci, cj := config.ChannelCostFor(sorted[i].channel, sorted[i].model), config.ChannelCostFor(sorted[j].channel, sorted[j].model)
			if ci != cj {
				return ci < cj
			}
			return sorted[i].channel.ChannelID < sorted[j].channel.ChannelID
		})
	case "free_first":
		// Free channels as a group before paid ones; inside each group,
		// order by effective cost.
		sort.SliceStable(sorted, func(i, j int) bool {
			fi, fj := config.IsFreeChannel(sorted[i].channel), config.IsFreeChannel(sorted[j].channel)
			if fi != fj {
				return fi
			}
			ci, cj := config.ChannelCostFor(sorted[i].channel, sorted[i].model), config.ChannelCostFor(sorted[j].channel, sorted[j].model)
			if ci != cj {
				return ci < cj
			}
			return sorted[i].channel.ChannelID < sorted[j].channel.ChannelID
		})
	case "latency":
		// Sort by latency ascending (faster first). The original implementation had the comparison reversed, ranking low-latency channels behind.
		sort.SliceStable(sorted, func(i, j int) bool {
			li, lj := candidateLatencyMs(sorted[i]), candidateLatencyMs(sorted[j])
			if li != lj {
				return li < lj
			}
			return sorted[i].channel.ChannelID < sorted[j].channel.ChannelID
		})
	case "throughput":
		sort.SliceStable(sorted, func(i, j int) bool {
			ti, tj := throughputScore(sorted[i].channel.ChannelType), throughputScore(sorted[j].channel.ChannelType)
			if ti != tj {
				return ti > tj
			}
			return sorted[i].channel.ChannelID < sorted[j].channel.ChannelID
		})
	}

	return sorted
}

// candidateLatencyMs prefers the measured P95 for the channel; with no samples it
// falls back to the model/channel heuristic so that a cold start still sorts sensibly.
func candidateLatencyMs(c expandedCandidate) float64 {
	if p95 := GetP95Latency(c.channel.ChannelID); p95 > 0 {
		return p95
	}
	return estimatePlanStepLatencyMs(PlanStep{Channel: c.channel, UpstreamModel: c.model})
}

func healthScore(status string) int {
	switch status {
	case "healthy":
		return 2
	case "unknown":
		return 1
	default:
		return 0
	}
}

func throughputScore(channelType string) int {
	// platform channels typically have higher throughput
	if channelType == "platform" {
		return 2
	}
	return 1
}

// lookupChannel resolves a channel: it prefers a configured channel; a `grant://{id}` prefix
// constructs a Token market Grant virtual channel (forwarded through the enterprise relay).
func (r *Resolver) lookupChannel(channelID string) (config.Channel, bool) {
	if ch, ok := r.configSvc.GetChannel(channelID); ok {
		return ch, true
	}
	if config.IsMarketGrantChannelID(channelID) {
		return r.marketGrantChannel(channelID), true
	}
	return config.Channel{}, false
}

// marketGrantChannel constructs the virtual channel for a Token market Grant. The relay base is the currently selected Grant relay.
// Health comes from the platform snapshot status (R2-2): active -> healthy, exhausted/expired/revoked -> down, unknown -> unknown.
func (r *Resolver) marketGrantChannel(channelID string) config.Channel {
	grantID := strings.TrimPrefix(channelID, config.MarketGrantChannelPrefix)
	return config.Channel{
		ChannelID:    channelID,
		ChannelType:  "market_grant",
		ProviderType: "market_grant",
		Source:       "market_grant",
		DisplayName:  "Token Market Grant",
		BaseURL:      r.configSvc.GetSelectedGrantRelayURL(),
		Enabled:      true,
		HealthStatus: marketGrantHealth(r.configSvc.MarketGrantStatus(grantID)),
	}
}

// marketGrantHealth maps Grant status to channel health.
func marketGrantHealth(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return "healthy"
	case "exhausted", "expired", "revoked", "suspended", "distributed":
		return "down"
	default:
		return "unknown"
	}
}

func (r *Resolver) appendSingleChannelStep(steps *[]PlanStep, comboStep config.ModelComboStep, role string) bool {
	if comboStep.ChannelID != "" {
		if channel, ok := r.lookupChannel(comboStep.ChannelID); ok && channel.Enabled {
			*steps = append(*steps, PlanStep{
				Channel:       channel,
				UpstreamModel: comboStep.Model,
				StepRole:      role,
			})
			return true
		}
	}

	channels, normalizedModel := r.configSvc.ResolveChannelsForModel(comboStep.Model)
	if normalizedModel == "" {
		normalizedModel = comboStep.Model
	}
	if len(channels) == 0 {
		return false
	}
	*steps = append(*steps, PlanStep{
		Channel:       channels[0],
		UpstreamModel: normalizedModel,
		StepRole:      role,
	})
	return true
}

func (r *Resolver) rotateSteps(model string, candidates []PlanStep, stickyLimit int) []PlanStep {
	if stickyLimit <= 0 {
		stickyLimit = 1
	}

	key := model
	if key == "" {
		key = "__default__"
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	current := r.state[key]
	index := 0
	if len(candidates) > 0 {
		index = current.Index % len(candidates)
	}

	ordered := make([]PlanStep, 0, len(candidates))
	ordered = append(ordered, candidates[index:]...)
	ordered = append(ordered, candidates[:index]...)

	current.Count++
	if current.Count >= stickyLimit {
		current.Index = (index + 1) % len(candidates)
		current.Count = 0
	} else {
		current.Index = index
	}
	r.state[key] = current
	return ordered
}

// FilterCandidatesByConstraints filters plan steps based on request-level constraints.
// Supported constraints: max_price, max_latency_ms, data_policy.
// If filtering eliminates all candidates, returns nil so the caller can handle the empty case.
func (r *Resolver) FilterCandidatesByConstraints(candidates []PlanStep, constraints map[string]any) []PlanStep {
	if len(constraints) == 0 || len(candidates) == 0 {
		return candidates
	}

	filtered := make([]PlanStep, 0, len(candidates))
	for _, step := range candidates {
		if r.passesConstraints(step, constraints) {
			filtered = append(filtered, step)
		}
	}

	if len(filtered) == 0 {
		// All candidates filtered out by constraints — return nil to signal no valid candidates
		return nil
	}
	return filtered
}

func (r *Resolver) passesConstraints(step PlanStep, constraints map[string]any) bool {
	// max_price: exclude if channel model cost exceeds the limit
	if v, ok := constraints["max_price"]; ok {
		if maxPrice, ok := toFloat64(v); ok && maxPrice > 0 {
			cost := config.ModelCost(step.UpstreamModel)
			if cost > maxPrice {
				return false
			}
		}
	}

	// max_latency_ms: exclude if estimated step latency exceeds the limit
	if v, ok := constraints["max_latency_ms"]; ok {
		if maxLatency, ok := toFloat64(v); ok && maxLatency > 0 {
			estLatency := estimatePlanStepLatencyMs(step)
			if estLatency > maxLatency {
				return false
			}
		}
	}

	// data_policy: filter by channel type
	if v, ok := constraints["data_policy"]; ok {
		if policy, ok := v.(string); ok {
			switch policy {
			case "local_only":
				if step.Channel.ChannelType != "custom" {
					return false
				}
			case "cloud_only":
				if step.Channel.ChannelType != "platform" {
					return false
				}
				// "any" or empty: no filtering
			}
		}
	}

	return true
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		if f, err := n.Float64(); err == nil {
			return f, true
		}
	}
	return 0, false
}

func estimateChannelLatencyMs(channelType string) float64 {
	// Heuristic baseline retained as fallback.
	switch channelType {
	case "custom":
		return 500
	case "platform":
		return 1500
	default:
		return 1000
	}
}

func estimatePlanStepLatencyMs(step PlanStep) float64 {
	if p95 := GetP95Latency(step.Channel.ChannelID); p95 > 0 {
		return p95
	}
	// Prefer model-name heuristics when available; otherwise fall back to channel heuristic.
	model := strings.ToLower(strings.TrimSpace(step.UpstreamModel))
	switch {
	case strings.Contains(model, "flash"), strings.Contains(model, "mini"), strings.Contains(model, "haiku"), strings.Contains(model, "nano"):
		return 600
	case strings.Contains(model, "pro"), strings.Contains(model, "sonnet"), strings.Contains(model, "4o"), strings.Contains(model, "gpt-4"):
		return 1400
	case strings.Contains(model, "opus"), strings.Contains(model, "reasoner"):
		return 2200
	default:
		return estimateChannelLatencyMs(step.Channel.ChannelType)
	}
}

// sortByTaskType reorders plan steps based on the request task type.
// For "tools" requests, channels with better tool-calling support are prioritized first.
// For other task types, the original order is preserved.
func (r *Resolver) sortByTaskType(steps []PlanStep, taskType string) []PlanStep {
	if len(steps) <= 1 || taskType == "" || taskType == "chat" {
		return steps
	}

	switch taskType {
	case "tools":
		// For tools requests, prioritize channels known for good tool-calling support
		// OpenAI, Anthropic, and other tool-capable providers first
		toolFriendly := make([]PlanStep, 0, len(steps))
		others := make([]PlanStep, 0, len(steps))
		for _, step := range steps {
			pt := step.Channel.ProviderType
			if pt == "openai" || pt == "anthropic" || pt == "google" || pt == "openrouter" {
				toolFriendly = append(toolFriendly, step)
			} else {
				others = append(others, step)
			}
		}
		return append(toolFriendly, others...)

	case "json", "structured_output":
		// For JSON/structured output, prefer providers with reliable JSON mode
		jsonFriendly := make([]PlanStep, 0, len(steps))
		others := make([]PlanStep, 0, len(steps))
		for _, step := range steps {
			pt := step.Channel.ProviderType
			if pt == "openai" || pt == "anthropic" || pt == "google" {
				jsonFriendly = append(jsonFriendly, step)
			} else {
				others = append(others, step)
			}
		}
		return append(jsonFriendly, others...)

	case "long_context":
		// For long context, prefer providers/platform channels known for large context windows
		longCtx := make([]PlanStep, 0, len(steps))
		others := make([]PlanStep, 0, len(steps))
		for _, step := range steps {
			if step.Channel.ChannelType == "platform" {
				longCtx = append(longCtx, step)
			} else {
				others = append(others, step)
			}
		}
		return append(longCtx, others...)

	case "batch_low_cost":
		// For batch/low-cost tasks, prefer the cheapest providers
		batchFriendly := make([]PlanStep, 0, len(steps))
		others := make([]PlanStep, 0, len(steps))
		for _, step := range steps {
			pt := step.Channel.ProviderType
			if pt == "google" || pt == "openrouter" || pt == "deepseek" {
				batchFriendly = append(batchFriendly, step)
			} else {
				others = append(others, step)
			}
		}
		return append(batchFriendly, others...)

	default:
		return steps
	}
}

// NormalizeStrategyPref normalizes quick strategy aliases. The UI (GetQuickStrategies/ComboPage) and
// cloud Combos use underscore spelling (stable_first / cost_first / quality_first / balanced), while
// route scoring uses the hyphenated standard form (stability-first / cost-first / speed-first /
// quality-first); failing to normalize would invalidate the entire strategy-scenario mapping matrix
// (Combo.0830.md §3.3) for real data.
// Unrecognized values are returned as-is after normalization (treated as balanced, no bonus).
func NormalizeStrategyPref(pref string) string {
	p := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(pref, "_", "-")))
	if p == "stable-first" {
		p = "stability-first"
	}
	return p
}

// applyIntentRouting applies safety filtering and fit re-ranking to candidate steps by intent (v0.2.0 M3.1-M3.3).
// pref is the quick strategy preference (stability-first / cost-first / speed-first / quality-first,
// also accepting underscore spelling and balanced); an empty string is treated as balanced.
func (r *Resolver) applyIntentRouting(steps []PlanStep, intent *IntentContext, pref string) ([]PlanStep, error) {
	if intent == nil || len(steps) == 0 {
		return steps, nil
	}
	pref = NormalizeStrategyPref(pref)

	// M3.3 safety truncation: sensitive intents force local_only; error out when there is no local channel, to keep sensitive data from leaving the cloud
	if intent.SecurityLevel == "sensitive" {
		filtered := r.FilterCandidatesByConstraints(steps, map[string]any{"data_policy": "local_only"})
		if len(filtered) == 0 {
			return nil, &RoutingError{Type: "routing_error", Message: "sensitive intent requires a local-only (custom) channel"}
		}
		steps = filtered
	}

	if len(steps) <= 1 {
		return steps, nil
	}

	// Re-rank by scenario + strategy combination; the highest score becomes the primary
	ordered := make([]PlanStep, len(steps))
	copy(ordered, steps)
	sort.SliceStable(ordered, func(i, j int) bool {
		return r.calculateIntentFitScore(ordered[i], intent, pref) >
			r.calculateIntentFitScore(ordered[j], intent, pref)
	})
	return ordered, nil
}

// calculateIntentFitScore computes the "step × intent × strategy" fit score (v0.2.0 M3.1/M3.2).
// The strategy-scenario mapping matrix (§3.3) is implemented as bonuses: stability/quality favor
// large models (W_iq=0.8), cost favors lightweight high-value models (W_cost=0.7), and speed favors
// low-latency models.
// ponytail: rules are heuristic based on model-name keywords; for precise scoring, read pricing and P95 latency from model-catalog.
func (r *Resolver) calculateIntentFitScore(step PlanStep, intent *IntentContext, pref string) float64 {
	score := 100.0
	model := strings.ToLower(step.UpstreamModel)

	switch intent.Scenario {
	case "code_logic":
		if intent.RequiredIQ == "high" {
			// High-IQ requirement: prefer Claude Sonnet / GPT-4 family / DeepSeek
			if strings.Contains(model, "sonnet") || strings.Contains(model, "gpt-4") || strings.Contains(model, "deepseek") {
				score += 50
			}
			// Small models / Flash variants lose points
			if strings.Contains(model, "flash") || strings.Contains(model, "mini") || strings.Contains(model, "haiku") {
				score -= 40
			}
		}
		if pref == "cost-first" {
			if strings.Contains(model, "deepseek") || strings.Contains(model, "qwen") {
				score += 35
			}
		}
	case "image_gen":
		// Image generation models come first; text models lose a lot of points
		if strings.Contains(model, "dall-e") || strings.Contains(model, "midjourney") || strings.Contains(model, "stable-diffusion") || strings.Contains(model, "flux") {
			score += 60
		}
		if strings.Contains(model, "gpt-4") || strings.Contains(model, "claude") || strings.Contains(model, "sonnet") {
			score -= 50
		}
		if pref == "stability-first" || pref == "quality-first" {
			if strings.Contains(model, "dall-e-3") || strings.Contains(model, "midjourney") {
				score += 30
			}
		}
	case "creative", "casual":
		// Creative/casual chat favors low-cost, low-latency lightweight models
		if strings.Contains(model, "flash") || strings.Contains(model, "mini") || strings.Contains(model, "haiku") {
			score += 40
		}
	}

	// Rule D: fine-tune by intent tag
	for _, tag := range intent.Tags {
		switch tag {
		case "math":
			if strings.Contains(model, "reasoner") {
				score += 30 // Math/CoT favors deep reasoning models
			}
		case "react":
			if strings.Contains(model, "claude") {
				score += 20 // Claude has an edge in the React ecosystem
			}
		case "svg":
			if strings.Contains(model, "stable-diffusion") {
				score += 25 // Vector/drawing: SD excels
			}
		}
	}

	// Strategy weighting (the bonus implementation of the §3.3 weight matrix)
	switch pref {
	case "stability-first", "quality-first":
		// Large-model bonus; note that lightweight variants such as gpt-4o-mini contain the "gpt-4"
		// substring but are small models and should not receive quality/stability bonuses
		lightweight := strings.Contains(model, "mini") || strings.Contains(model, "flash") || strings.Contains(model, "haiku")
		if !lightweight && (strings.Contains(model, "sonnet") || strings.Contains(model, "gpt-4") || strings.Contains(model, "opus")) {
			score += 15
		}
	case "cost-first":
		if strings.Contains(model, "mini") || strings.Contains(model, "flash") || strings.Contains(model, "haiku") || strings.Contains(model, "deepseek") {
			score += 15
		}
	case "speed-first":
		if strings.Contains(model, "flash") || strings.Contains(model, "mini") || strings.Contains(model, "haiku") {
			score += 15
		}
	case "tools-first":
		// Tool calling fails silently on weak models: prefer the providers
		// with the strongest tool implementations, then tool-strong models.
		switch step.Channel.ProviderType {
		case "openai", "anthropic", "google":
			score += 12
		}
		if strings.Contains(model, "gpt") || strings.Contains(model, "claude") || strings.Contains(model, "sonnet") {
			score += 6
		}
	}

	return score
}
