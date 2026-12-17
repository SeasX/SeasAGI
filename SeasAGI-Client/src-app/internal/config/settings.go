package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
)

func (s *Service) GetConfig() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfg := s.config
	if cfg.RoutingStrategy == "" {
		cfg.RoutingStrategy = "fallback"
	}
	if cfg.StickyChannelUse <= 0 {
		cfg.StickyChannelUse = 2
	}
	return cfg
}

func (s *Service) GetOptimizationConfig() OptimizationConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.Optimizations == nil {
		return defaultOptimizationConfig()
	}
	return *s.config.Optimizations
}

func (s *Service) SetOptimizationConfig(cfg OptimizationConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.Mode == "" {
		cfg.Mode = "value_first"
	}
	s.config.Optimizations = &cfg
	return s.saveLocked()
}

// optimizationTaskAliases normalizes task-type aliases from the gateway/request into the five optimization scenarios.
var optimizationTaskAliases = map[string]string{
	"general_chat":      "general_chat",
	"general":           "general_chat",
	"chat":              "general_chat",
	"tool_calling":      "tool_calling",
	"tool_call":         "tool_calling",
	"tools":             "tool_calling",
	"structured_output": "structured_output",
	"structured":        "structured_output",
	"json":              "structured_output",
	"long_context":      "long_context",
	"long":              "long_context",
	"vision":            "vision",
	"image":             "vision",
	"multimodal":        "vision",
}

// NormalizeOptimizationTaskType normalizes the task type; unknown values are returned as-is (an empty string stays empty).
func NormalizeOptimizationTaskType(taskType string) string {
	key := strings.ToLower(strings.TrimSpace(taskType))
	if key == "" {
		return ""
	}
	if normalized, ok := optimizationTaskAliases[key]; ok {
		return normalized
	}
	return key
}

// ActiveOptimizationScenario returns the currently globally enabled optimization scenario; returns false when none is enabled.
func ActiveOptimizationScenario(cfg *OptimizationConfig) (OptimizationScenario, bool) {
	if cfg == nil || cfg.ActiveScenario == "" {
		return OptimizationScenario{}, false
	}
	active := NormalizeOptimizationTaskType(cfg.ActiveScenario)
	for _, sc := range cfg.Scenarios {
		if NormalizeOptimizationTaskType(sc.TaskType) == active {
			return sc, true
		}
	}
	return OptimizationScenario{}, false
}

// GetOptimizationScenarios returns the currently active scenario and the five scenario configs (with default fallbacks).
func (s *Service) GetOptimizationScenarios() (string, []OptimizationScenario) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	active := ""
	scenarios := defaultOptimizationScenarios()
	if s.config.Optimizations != nil {
		active = NormalizeOptimizationTaskType(s.config.Optimizations.ActiveScenario)
		if len(s.config.Optimizations.Scenarios) > 0 {
			scenarios = append([]OptimizationScenario(nil), s.config.Optimizations.Scenarios...)
		}
	}
	return active, scenarios
}

// SetActiveOptimizationScenario globally enables a scenario; an empty string disables it.
func (s *Service) SetActiveOptimizationScenario(taskType string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config.Optimizations == nil {
		def := defaultOptimizationConfig()
		s.config.Optimizations = &def
	}
	normalized := NormalizeOptimizationTaskType(taskType)
	if normalized != "" {
		found := false
		for _, sc := range s.config.Optimizations.Scenarios {
			if NormalizeOptimizationTaskType(sc.TaskType) == normalized {
				found = true
				break
			}
		}
		if !found {
			for _, def := range defaultOptimizationScenarios() {
				if def.TaskType == normalized {
					s.config.Optimizations.Scenarios = append(s.config.Optimizations.Scenarios, def)
					found = true
					break
				}
			}
		}
		if !found {
			return fmt.Errorf("unknown optimization scenario: %s", taskType)
		}
	}
	s.config.Optimizations.ActiveScenario = normalized
	return s.saveLocked()
}

// UpdateOptimizationScenario updates the model combo and system prompt bound to a scenario.
func (s *Service) UpdateOptimizationScenario(sc OptimizationScenario) (OptimizationScenario, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config.Optimizations == nil {
		def := defaultOptimizationConfig()
		s.config.Optimizations = &def
	}
	normalized := NormalizeOptimizationTaskType(sc.TaskType)
	if normalized == "" {
		return OptimizationScenario{}, errors.New("task_type is required")
	}
	sc.TaskType = normalized
	sc.ComboName = strings.TrimSpace(sc.ComboName)
	sc.SystemPrompt = strings.TrimSpace(sc.SystemPrompt)
	if len(sc.SystemPrompt) > maxOptimizationPromptLen {
		return OptimizationScenario{}, fmt.Errorf("system_prompt too long (max %d characters)", maxOptimizationPromptLen)
	}
	for i := range s.config.Optimizations.Scenarios {
		if NormalizeOptimizationTaskType(s.config.Optimizations.Scenarios[i].TaskType) == normalized {
			s.config.Optimizations.Scenarios[i] = sc
			return sc, s.saveLocked()
		}
	}
	known := false
	for _, def := range defaultOptimizationScenarios() {
		if def.TaskType == normalized {
			known = true
			break
		}
	}
	if !known {
		return OptimizationScenario{}, fmt.Errorf("unknown optimization scenario: %s", normalized)
	}
	s.config.Optimizations.Scenarios = append(s.config.Optimizations.Scenarios, sc)
	return sc, s.saveLocked()
}

// ResetOptimizationScenario restores a scenario to its factory configuration.
func (s *Service) ResetOptimizationScenario(taskType string) (OptimizationScenario, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized := NormalizeOptimizationTaskType(taskType)
	var def OptimizationScenario
	found := false
	for _, item := range defaultOptimizationScenarios() {
		if item.TaskType == normalized {
			def = item
			found = true
			break
		}
	}
	if !found {
		return OptimizationScenario{}, fmt.Errorf("unknown optimization scenario: %s", taskType)
	}
	if s.config.Optimizations == nil {
		cfg := defaultOptimizationConfig()
		s.config.Optimizations = &cfg
		return def, s.saveLocked()
	}
	replaced := false
	for i := range s.config.Optimizations.Scenarios {
		if NormalizeOptimizationTaskType(s.config.Optimizations.Scenarios[i].TaskType) == normalized {
			s.config.Optimizations.Scenarios[i] = def
			replaced = true
			break
		}
	}
	if !replaced {
		s.config.Optimizations.Scenarios = append(s.config.Optimizations.Scenarios, def)
	}
	return def, s.saveLocked()
}

const maxOptimizationPromptLen = 8000

func (s *Service) GetRateLimitConfig() RateLimitConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.RateLimit == nil {
		return RateLimitConfig{
			Enabled:       false,
			DefaultRPM:    60,
			MinIntervalMs: 350,
			MaxConcurrent: 6,
			MaxWaitMs:     15000,
		}
	}
	return *s.config.RateLimit
}

func (s *Service) SetRateLimitConfig(cfg RateLimitConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.RateLimit = &cfg
	return s.saveLocked()
}

func (s *Service) GetSecurityConfig() SecurityConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.Security == nil {
		return defaultSecurityConfig()
	}
	return *s.config.Security
}

func (s *Service) SetSecurityConfig(cfg SecurityConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.PromptInjectionAction == "" {
		cfg.PromptInjectionAction = PromptInjectionLog
	}
	s.config.Security = &cfg
	return s.saveLocked()
}

// GetSemanticRouting returns the semantic routing config; returns a safe default (disabled) when unconfigured.
func (s *Service) GetSemanticRouting() SemanticRoutingConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.SemanticRouting == nil {
		return defaultSemanticRoutingConfig()
	}
	return normalizeSemanticRouting(*s.config.SemanticRouting)
}

// SetSemanticRouting saves the semantic routing config; empty fields are normalized to safe defaults.
func (s *Service) SetSemanticRouting(cfg SemanticRoutingConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized := normalizeSemanticRouting(cfg)
	s.config.SemanticRouting = &normalized
	return s.saveLocked()
}

func defaultSemanticRoutingConfig() SemanticRoutingConfig {
	return SemanticRoutingConfig{
		Alias:               "auto",
		ClassifierTimeoutMS: 1000,
		MinConfidence:       0.5,
		MaxInputBytes:       8192,
	}
}

func normalizeSemanticRouting(cfg SemanticRoutingConfig) SemanticRoutingConfig {
	if cfg.Alias == "" {
		cfg.Alias = "auto"
	}
	if cfg.ClassifierTimeoutMS <= 0 {
		cfg.ClassifierTimeoutMS = 1000
	}
	if cfg.MinConfidence <= 0 || cfg.MinConfidence > 1 {
		cfg.MinConfidence = 0.5
	}
	if cfg.MaxInputBytes <= 0 {
		cfg.MaxInputBytes = 8192
	}
	candidates := make([]SemanticCandidate, 0, len(cfg.Candidates))
	seen := make(map[string]bool, len(cfg.Candidates))
	for _, c := range cfg.Candidates {
		if c.ID == "" || c.Model == "" || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		candidates = append(candidates, c)
	}
	cfg.Candidates = candidates
	// Use the first candidate when the default candidate is missing or invalid, avoiding request failures from a config error.
	if cfg.DefaultCandidate == "" || !seen[cfg.DefaultCandidate] {
		cfg.DefaultCandidate = ""
		if len(candidates) > 0 {
			cfg.DefaultCandidate = candidates[0].ID
		}
	}
	return cfg
}

// GetAttribution returns the local default project/cost-center attribution; empty when unconfigured.
func (s *Service) GetAttribution() AttributionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.Attribution == nil {
		return AttributionConfig{}
	}
	return *s.config.Attribution
}

// SetAttribution saves the default attribution; an empty value means no default.
func (s *Service) SetAttribution(cfg AttributionConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.Attribution = &cfg
	return s.saveLocked()
}

// Pricing sync defaults and bounds.
const (
	DefaultPricingSyncIntervalHours  = 24
	DefaultPricingSyncTimeoutSeconds = 30
	maxPricingSyncIntervalHours      = 24 * 30
	maxPricingSyncTimeoutSeconds     = 300
)

func normalizePricingSync(cfg PricingSyncConfig) PricingSyncConfig {
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.IntervalHours <= 0 {
		cfg.IntervalHours = DefaultPricingSyncIntervalHours
	}
	if cfg.IntervalHours > maxPricingSyncIntervalHours {
		cfg.IntervalHours = maxPricingSyncIntervalHours
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = DefaultPricingSyncTimeoutSeconds
	}
	if cfg.TimeoutSeconds > maxPricingSyncTimeoutSeconds {
		cfg.TimeoutSeconds = maxPricingSyncTimeoutSeconds
	}
	return cfg
}

// GetPricingSyncConfig returns the model price sync config; automatic sync is
// on by default (every 24h from the public models.dev catalog).
func (s *Service) GetPricingSyncConfig() PricingSyncConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.PricingSync == nil {
		return normalizePricingSync(PricingSyncConfig{Enabled: true})
	}
	return normalizePricingSync(*s.config.PricingSync)
}

// SetPricingSyncConfig validates and persists the price sync config. A custom
// URL (mirror) must be HTTPS, or HTTP on loopback.
func (s *Service) SetPricingSyncConfig(cfg PricingSyncConfig) error {
	cfg = normalizePricingSync(cfg)
	if cfg.URL != "" {
		if err := urlguard.ValidateSecureURL(cfg.URL, true); err != nil {
			return fmt.Errorf("invalid pricing sync url: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.PricingSync = &cfg
	return s.saveLocked()
}

// GetResponseCacheConfig returns the response cache config; disabled by default.
func (s *Service) GetResponseCacheConfig() ResponseCacheConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.ResponseCache == nil {
		return ResponseCacheConfig{Enabled: false, TTLSeconds: 300, MaxEntries: 1000}
	}
	cfg := *s.config.ResponseCache
	if cfg.TTLSeconds <= 0 {
		cfg.TTLSeconds = 300
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 1000
	}
	return cfg
}

// SetResponseCacheConfig persists the response cache config.
func (s *Service) SetResponseCacheConfig(cfg ResponseCacheConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.TTLSeconds <= 0 {
		cfg.TTLSeconds = 300
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 1000
	}
	s.config.ResponseCache = &cfg
	return s.saveLocked()
}

// GetMITMRoutingConfig returns the MITM routing mapping config. Returns the passthrough default when unconfigured.
func (s *Service) GetMITMRoutingConfig() MITMRoutingConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.MITMRouting == nil {
		return MITMRoutingConfig{DefaultAction: MITMActionPassThrough}
	}
	return *s.config.MITMRouting
}

// SetMITMRoutingConfig validates and persists the MITM routing mapping config.
func (s *Service) SetMITMRoutingConfig(cfg MITMRoutingConfig) error {
	normalized, err := normalizeMITMRoutingConfig(cfg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.MITMRouting = &normalized
	return s.saveLocked()
}

func isValidMITMAction(action string) bool {
	switch action {
	case MITMActionPassThrough, MITMActionCombo, MITMActionModel, MITMActionMarketAsset:
		return true
	}
	return false
}

func normalizeMITMRoutingConfig(cfg MITMRoutingConfig) (MITMRoutingConfig, error) {
	cfg.DefaultAction = strings.ToLower(strings.TrimSpace(cfg.DefaultAction))
	if cfg.DefaultAction == "" {
		cfg.DefaultAction = MITMActionPassThrough
	}
	if !isValidMITMAction(cfg.DefaultAction) {
		return cfg, fmt.Errorf("invalid mitm default_action: %s", cfg.DefaultAction)
	}
	cfg.DefaultCombo = strings.TrimSpace(cfg.DefaultCombo)
	cfg.DefaultModel = strings.TrimSpace(cfg.DefaultModel)
	if cfg.DefaultAction == MITMActionCombo && cfg.DefaultCombo == "" {
		return cfg, errors.New("mitm default_action=combo requires default_combo_name")
	}
	if cfg.DefaultAction == MITMActionModel && cfg.DefaultModel == "" {
		return cfg, errors.New("mitm default_action=model requires default_model")
	}

	cfg.SecurityMode = strings.ToLower(strings.TrimSpace(cfg.SecurityMode))
	if cfg.SecurityMode == "" {
		cfg.SecurityMode = MITMSecurityLenient
	}
	if cfg.SecurityMode != MITMSecurityLenient && cfg.SecurityMode != MITMSecurityStrict {
		return cfg, fmt.Errorf("invalid mitm security_mode: %s", cfg.SecurityMode)
	}

	seen := make(map[string]struct{}, len(cfg.Rules))
	rules := make([]MITMRoutingRule, 0, len(cfg.Rules))
	for _, rule := range cfg.Rules {
		rule.ID = strings.TrimSpace(rule.ID)
		if rule.ID == "" {
			rule.ID = generateComboID()
		}
		if _, dup := seen[rule.ID]; dup {
			continue
		}
		seen[rule.ID] = struct{}{}
		rule.TargetID = strings.TrimSpace(rule.TargetID)
		rule.EndpointPath = strings.TrimSpace(rule.EndpointPath)
		rule.RequestModel = strings.TrimSpace(rule.RequestModel)
		rule.ComboName = strings.TrimSpace(rule.ComboName)
		rule.Model = strings.TrimSpace(rule.Model)
		rule.GrantID = strings.TrimSpace(rule.GrantID)
		// Only local rules are persisted (enterprise rules are kept in memory and not written to disk).
		rule.Source = MITMRuleSourceLocal
		rule.Action = strings.ToLower(strings.TrimSpace(rule.Action))
		if rule.Action == "" {
			rule.Action = MITMActionPassThrough
		}
		if !isValidMITMAction(rule.Action) {
			return cfg, fmt.Errorf("invalid mitm rule action: %s", rule.Action)
		}
		if rule.Action == MITMActionCombo && rule.ComboName == "" {
			return cfg, fmt.Errorf("mitm rule %s action=combo requires combo_name", rule.ID)
		}
		if rule.Action == MITMActionModel && rule.Model == "" {
			return cfg, fmt.Errorf("mitm rule %s action=model requires model", rule.ID)
		}
		if rule.Action == MITMActionMarketAsset && rule.GrantID == "" {
			return cfg, fmt.Errorf("mitm rule %s action=market_asset requires grant_id", rule.ID)
		}
		rules = append(rules, rule)
	}
	cfg.Rules = rules
	return cfg, nil
}

// SetRTKConfig sets and persists the RTK Token compression config.
func (s *Service) SetRTKConfig(enabled bool, maxOutputChars int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.RTKEnabled = enabled
	if maxOutputChars > 0 {
		s.config.RTKMaxOutputChars = maxOutputChars
	}
	return s.saveLocked()
}

// SetContextCompactConfig persists the session context compaction switch and budgets.
// Non-positive budgets keep their previous values so the UI can send partial updates.
func (s *Service) SetContextCompactConfig(enabled bool, maxTokens, userTokens, toolTokens int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.ContextCompactEnabled = enabled
	if maxTokens > 0 {
		s.config.ContextCompactMaxTokens = maxTokens
	}
	if userTokens > 0 {
		s.config.ContextCompactUserTokens = userTokens
	}
	if toolTokens > 0 {
		s.config.ContextCompactToolTokens = toolTokens
	}
	return s.saveLocked()
}

// SetCavemanConfig sets and persists the Caveman output trimming config.
func (s *Service) SetCavemanConfig(enabled bool, style string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.CavemanEnabled = enabled
	if style != "" {
		s.config.CavemanStyle = style
	}
	return s.saveLocked()
}

// SetTLSFingerprintProfile sets and persists the outbound TLS fingerprint profile; an empty string restores the Go default.
func (s *Service) SetTLSFingerprintProfile(profile string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.TLSFingerprintProfile = profile
	return s.saveLocked()
}

func (s *Service) SetDefaultModel(modelName, channelID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.DefaultModel = modelName
	s.config.DefaultChannelID = channelID
	_ = s.saveLocked()
}

func (s *Service) GetDefaultComboName() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.DefaultComboName
}

func (s *Service) SetDefaultComboName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.DefaultComboName = name
	_ = s.saveLocked()
}

func (s *Service) GetPlatformAPIBaseURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.PlatformAPIBaseURL == "" {
		return defaultPlatformAPIBaseURL
	}
	return s.config.PlatformAPIBaseURL
}

func (s *Service) SetPlatformAPIBaseURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	// The platform API address carries the access token; only https is allowed (http is allowed for local loopback) and it must not point to a link-local address.
	if err := urlguard.ValidateSecureURL(rawURL, true); err != nil {
		return fmt.Errorf("invalid platform api base url: %w", err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid platform api base url: %w", err)
	}
	if err := urlguard.RejectLinkLocalHost(u.Host); err != nil {
		return fmt.Errorf("invalid platform api base url: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.PlatformAPIBaseURL = rawURL
	return s.saveLocked()
}

// validateChannelBaseURL validates a channel BaseURL; an empty value means using the channel's default endpoint and is skipped.
func validateChannelBaseURL(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return nil
	}
	if err := urlguard.ValidateSecureURL(rawURL, true); err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	if err := urlguard.RejectLinkLocalHost(u.Host); err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	return nil
}

func (s *Service) GetSelectedGrantID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.SelectedGrantID
}

func (s *Service) GetSelectedGrantRelayURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.SelectedGrantRelayURL
}

// GetDeviceID returns the persistent installation id used for
// presence and activity reporting (TM-6/TM-7); empty until set.
func (s *Service) GetDeviceID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.DeviceID
}

func (s *Service) SetDeviceID(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.DeviceID = id
	return s.saveLocked()
}

// SetMarketGrantStatuses updates the latest known status of Token market Grants, so routing maps channel health based on it (R2-2).
func (s *Service) SetMarketGrantStatuses(statuses map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grantStatuses == nil {
		s.grantStatuses = make(map[string]string)
	}
	for grantID, status := range statuses {
		s.grantStatuses[grantID] = status
	}
}

// MarketGrantStatus returns the latest known status of a Grant; returns an empty string when unknown.
func (s *Service) MarketGrantStatus(grantID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.grantStatuses[grantID]
}

func (s *Service) SetSelectedGrant(grantID, relayURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.SelectedGrantID = grantID
	s.config.SelectedGrantRelayURL = relayURL
	return s.saveLocked()
}

// GetGrantFallbackToBYOK returns whether falling back to the user's own Key is allowed after an explicit Grant fails.
// Defaults to false: report the error directly when subscription routing fails, to avoid silently incurring BYOK costs.
func (s *Service) GetGrantFallbackToBYOK() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.GrantFallbackToBYOK
}

// SetGrantFallbackToBYOK persists the fallback policy.
func (s *Service) SetGrantFallbackToBYOK(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.GrantFallbackToBYOK = enabled
	return s.saveLocked()
}

// GetAgentResilience returns the normalized Agent resilience config; disabled when unset.
func (s *Service) GetAgentResilience() AgentResilienceConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.AgentResilience == nil {
		return AgentResilienceConfig{}.Normalized()
	}
	return s.config.AgentResilience.Normalized()
}

// SetAgentResilience persists the Agent resilience config (normalized, so out-of-range values are clamped).
func (s *Service) SetAgentResilience(cfg AgentResilienceConfig) error {
	normalized := cfg.Normalized()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.AgentResilience = &normalized
	return s.saveLocked()
}

// GetMarketNodeConfig returns the A-side node config (a copy); returns the zero value when unconfigured.
func (s *Service) GetMarketNodeConfig() MarketNodeConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.config.MarketNode == nil {
		return MarketNodeConfig{}
	}
	return *s.config.MarketNode
}

// SetMarketNodeConfig persists the A-side node config. The shared secret is not here; it is stored only in the system keychain.
func (s *Service) SetMarketNodeConfig(cfg MarketNodeConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := cfg
	s.config.MarketNode = &copied
	return s.saveLocked()
}

func (s *Service) SetAutoLaunch(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.AutoLaunch = enabled
	return s.saveLocked()
}

func (s *Service) SetAnalyticsEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.AnalyticsEnabled = enabled
	_ = s.saveLocked()
}

func (s *Service) UpdateRoutingSettings(strategy string, stickyUses int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	strategy = strings.TrimSpace(strategy)
	if strategy == "" {
		strategy = "fallback"
	}
	if stickyUses <= 0 {
		stickyUses = 2
	}
	s.config.RoutingStrategy = strategy
	s.config.StickyChannelUse = stickyUses
	return s.saveLocked()
}

func (s *Service) UpdateSetting(key string, value interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch key {
	case "locale":
		if v, ok := value.(string); ok {
			s.config.Locale = v
		}
	case "auto_update":
		if v, ok := value.(bool); ok {
			s.config.AutoUpdate = v
		}
	case "analytics_enabled":
		if v, ok := value.(bool); ok {
			s.config.AnalyticsEnabled = v
		}
	case "log_retention_days":
		if v, ok := value.(int); ok {
			s.config.LogRetentionDays = v
		}
	case "listen_port":
		if v, ok := value.(int); ok && v >= 1024 && v <= 65535 {
			s.config.ListenPort = v
		}
	}
	return s.saveLocked()
}

func (s *Service) GetSetting(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch key {
	case "locale":
		return s.config.Locale
	case "auto_update":
		if s.config.AutoUpdate {
			return "true"
		}
		return "false"
	case "analytics_enabled":
		if s.config.AnalyticsEnabled {
			return "true"
		}
		return "false"
	case "log_retention_days":
		return fmt.Sprintf("%d", s.config.LogRetentionDays)
	}
	return ""
}

// SetPluginEnabled persists one plugin's enable override (Plugin Management page).
func (s *Service) SetPluginEnabled(name string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config.PluginEnabled == nil {
		s.config.PluginEnabled = make(map[string]bool)
	}
	s.config.PluginEnabled[name] = enabled
	return s.saveLocked()
}

// SetBudgetGuardBlock persists the budget-guard plugin's blocking mode.
func (s *Service) SetBudgetGuardBlock(block bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.BudgetGuardBlock = block
	return s.saveLocked()
}

// SetWebhookNotifyURL persists the webhook-notify plugin's target URL.
func (s *Service) SetWebhookNotifyURL(rawURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config.WebhookNotifyURL = strings.TrimSpace(rawURL)
	return s.saveLocked()
}
