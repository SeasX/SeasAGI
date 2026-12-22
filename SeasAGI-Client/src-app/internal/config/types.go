package config

import (
	"sync"
)

type AppConfig struct {
	ListenPort        int    `json:"listen_port"`
	DefaultModel      string `json:"default_model"`
	DefaultChannelID  string `json:"default_channel_id"`
	RoutingStrategy   string `json:"routing_strategy"`
	StickyChannelUse  int    `json:"sticky_channel_use"`
	AutoLaunch        bool   `json:"auto_launch"`
	AutoUpdate        bool   `json:"auto_update"`
	LogRetentionDays  int    `json:"log_retention_days"`
	AnalyticsEnabled  bool   `json:"analytics_enabled"`
	Locale            string `json:"locale"`
	RTKEnabled        bool   `json:"rtk_enabled"`
	RTKMaxOutputChars int    `json:"rtk_max_output_chars"`
	// Session context compaction (P1-2): off by default, enabled per user with explicit token budgets.
	ContextCompactEnabled    bool   `json:"context_compact_enabled"`
	ContextCompactMaxTokens  int    `json:"context_compact_max_tokens"`
	ContextCompactUserTokens int    `json:"context_compact_user_tokens"`
	ContextCompactToolTokens int    `json:"context_compact_tool_tokens"`
	CavemanEnabled           bool   `json:"caveman_enabled"`
	CavemanStyle             string `json:"caveman_style"`
	// TLSFingerprintProfile is the outbound TLS fingerprint profile ("chrome_124" / "firefox_120"); an empty string means no disguise (Go default).
	TLSFingerprintProfile string               `json:"tls_fingerprint_profile,omitempty"`
	ModelCombos           []ModelCombo         `json:"model_combos,omitempty"`
	ComboTemplates        []ModelCombo         `json:"combo_templates,omitempty"`
	Optimizations         *OptimizationConfig  `json:"optimizations,omitempty"`
	PlatformAPIBaseURL    string               `json:"platform_api_base_url,omitempty"`
	DefaultComboName      string               `json:"default_combo_name,omitempty"`
	RateLimit             *RateLimitConfig     `json:"rate_limit,omitempty"`
	Security              *SecurityConfig      `json:"security,omitempty"`
	ResponseCache         *ResponseCacheConfig `json:"response_cache,omitempty"`
	MITMRouting           *MITMRoutingConfig   `json:"mitm_routing,omitempty"`
	// SemanticRouting is client-side local semantic routing (P1-2); disabled by default, and once enabled it triggers only when the request model equals the alias.
	SemanticRouting *SemanticRoutingConfig `json:"semantic_routing,omitempty"`
	// Attribution is the local default project/cost-center attribution (P0-3); request headers can override it.
	Attribution *AttributionConfig `json:"attribution,omitempty"`
	// PricingSync controls runtime model price sync from models.dev; nil means
	// the defaults (enabled, every 24h, public URL).
	PricingSync           *PricingSyncConfig `json:"pricing_sync,omitempty"`
	SelectedGrantID       string             `json:"selected_grant_id,omitempty"`
	SelectedGrantRelayURL string             `json:"selected_grant_relay_url,omitempty"`
	DeviceID              string             `json:"device_id,omitempty"`
	// When GrantFallbackToBYOK is true, fall back to the user's own Key after an explicit subscription Grant forward fails;
	// defaults to false (fail closed) so users don't think they're using subscription quota while actually consuming their own Key.
	GrantFallbackToBYOK bool `json:"grant_fallback_to_byok,omitempty"`
	// AgentResilience configures upstream error interception and cooldown waiting for long-running
	// Agent tasks; nil (or enabled=false) keeps the default fail-fast routing.
	AgentResilience *AgentResilienceConfig `json:"agent_resilience,omitempty"`
	// MarketNode is the A-side node (Inbound Relay) config; the shared secret is stored only in the system keychain, not in the config file.
	MarketNode *MarketNodeConfig `json:"market_node,omitempty"`
	// PluginEnabled records per-plugin enable overrides set on the Plugin
	// Management page, keyed by plugin name (see internal/plugin names).
	// A missing key means the plugin's default state; for context-compact /
	// output-trim the RTKEnabled / CavemanEnabled fields above stay the
	// mirrored execution state the gateway pipeline reads.
	PluginEnabled map[string]bool `json:"plugin_enabled,omitempty"`
	// BudgetGuardBlock turns the budget-guard plugin from warn-only into
	// blocking once the monthly cost limit (RateLimit.MonthlyCostLimitUSD)
	// is reached. Default false: warnings only.
	BudgetGuardBlock bool `json:"budget_guard_block,omitempty"`
	// WebhookNotifyURL is the webhook-notify plugin's target; empty means
	// the plugin stays inert even when enabled.
	WebhookNotifyURL string `json:"webhook_notify_url,omitempty"`
}

// AgentResilienceConfig is the "Agent resilience mode": while nothing has been written to the
// client yet, channel-level upstream failures fail over to the next candidate instead of surfacing
// to the Agent, and when every candidate is temporarily unavailable (circuit open / cooling down /
// transient failure) the request is held until a channel recovers or MaxWaitSec elapses.
// It never changes Token Market Grant fail-closed semantics.
type AgentResilienceConfig struct {
	Enabled bool `json:"enabled"`
	// HoldOnAllFailed waits for recovery when every candidate is temporarily unavailable;
	// nil means true once the mode is enabled.
	HoldOnAllFailed *bool `json:"hold_on_all_failed,omitempty"`
	// MaxWaitSec bounds the total hold time of one request (default 60, max 600).
	MaxWaitSec int `json:"max_wait_sec,omitempty"`
	// RetryIntervalMs is the initial hold backoff (default 500, min 50); it doubles per round up to
	// MaxRetryIntervalMs (default 5000, max 60000).
	RetryIntervalMs    int `json:"retry_interval_ms,omitempty"`
	MaxRetryIntervalMs int `json:"max_retry_interval_ms,omitempty"`
	// FailoverOnChannelErrors fails over on channel-level 401/402/403/404 (and billing/quota 400s)
	// when more than one candidate exists; nil means true once the mode is enabled.
	FailoverOnChannelErrors *bool `json:"failover_on_channel_errors,omitempty"`
}

const (
	DefaultAgentResilienceMaxWaitSec         = 60
	MaxAgentResilienceMaxWaitSec             = 600
	DefaultAgentResilienceRetryIntervalMs    = 500
	MinAgentResilienceRetryIntervalMs        = 50
	DefaultAgentResilienceMaxRetryIntervalMs = 5000
	MaxAgentResilienceMaxRetryIntervalMs     = 60000
)

// Normalized returns a copy with defaults applied and values clamped into the safe range.
func (c AgentResilienceConfig) Normalized() AgentResilienceConfig {
	out := c
	if out.HoldOnAllFailed == nil {
		v := true
		out.HoldOnAllFailed = &v
	} else {
		v := *out.HoldOnAllFailed
		out.HoldOnAllFailed = &v
	}
	if out.FailoverOnChannelErrors == nil {
		v := true
		out.FailoverOnChannelErrors = &v
	} else {
		v := *out.FailoverOnChannelErrors
		out.FailoverOnChannelErrors = &v
	}
	if out.MaxWaitSec <= 0 {
		out.MaxWaitSec = DefaultAgentResilienceMaxWaitSec
	}
	if out.MaxWaitSec > MaxAgentResilienceMaxWaitSec {
		out.MaxWaitSec = MaxAgentResilienceMaxWaitSec
	}
	if out.RetryIntervalMs <= 0 {
		out.RetryIntervalMs = DefaultAgentResilienceRetryIntervalMs
	}
	if out.RetryIntervalMs < MinAgentResilienceRetryIntervalMs {
		out.RetryIntervalMs = MinAgentResilienceRetryIntervalMs
	}
	if out.MaxRetryIntervalMs <= 0 {
		out.MaxRetryIntervalMs = DefaultAgentResilienceMaxRetryIntervalMs
	}
	if out.MaxRetryIntervalMs > MaxAgentResilienceMaxRetryIntervalMs {
		out.MaxRetryIntervalMs = MaxAgentResilienceMaxRetryIntervalMs
	}
	if out.RetryIntervalMs > out.MaxRetryIntervalMs {
		out.RetryIntervalMs = out.MaxRetryIntervalMs
	}
	return out
}

// HoldEnabled reports whether all-candidates-unavailable requests should be held.
func (c AgentResilienceConfig) HoldEnabled() bool {
	return c.Enabled && (c.HoldOnAllFailed == nil || *c.HoldOnAllFailed)
}

// ChannelFailoverEnabled reports whether channel-level 4xx errors should fail over.
func (c AgentResilienceConfig) ChannelFailoverEnabled() bool {
	return c.Enabled && (c.FailoverOnChannelErrors == nil || *c.FailoverOnChannelErrors)
}

// MarketNodeConfig describes the A-side node's registration info and listening port.
type MarketNodeConfig struct {
	NodeID        string   `json:"node_id,omitempty"`
	NodeURL       string   `json:"node_url,omitempty"`
	Transport     string   `json:"transport,omitempty"` // url (default) | tunnel
	ListenPort    int      `json:"listen_port,omitempty"`
	Models        []string `json:"models,omitempty"`
	WireProtocols []string `json:"wire_protocols,omitempty"`
	Enabled       bool     `json:"enabled"`
	// TM-18: seller requires end-to-end encrypted calls on this
	// node (the node keypair itself lives in the system keychain,
	// never in this file).
	E2ERequired bool `json:"e2e_required,omitempty"`
}

// RateLimitConfig is the global rate limit config, modeled after OmniRoute's per-connection rateLimitOverrides.
type RateLimitConfig struct {
	Enabled             bool                         `json:"enabled"`
	DefaultRPM          int                          `json:"default_rpm"`                 // requests per minute; 0 = unlimited
	DefaultTPM          int                          `json:"default_tpm"`                 // tokens per minute; 0 = unlimited
	MinIntervalMs       int                          `json:"min_interval_ms"`             // minimum interval between requests (ms); 0 = unlimited
	MaxConcurrent       int                          `json:"max_concurrent"`              // max concurrency; 0 = unlimited
	MaxWaitMs           int                          `json:"max_wait_ms"`                 // max queue wait (ms), default 15000
	MonthlyCostLimitUSD float64                      `json:"monthly_cost_limit_usd"`      // monthly hard cost limit (USD); 0 = unlimited
	ChannelOverrides    map[string]*ChannelRateLimit `json:"channel_overrides,omitempty"` // per-channel overrides
}

// ChannelRateLimit is a per-channel rate limit override.
type ChannelRateLimit struct {
	RPM           int `json:"rpm"`             // 0 = use the global default
	TPM           int `json:"tpm"`             // 0 = use the global default
	MinIntervalMs int `json:"min_interval_ms"` // 0 = use the global default
	MaxConcurrent int `json:"max_concurrent"`  // 0 = use the global default
}

// Prompt injection handling policy.
const (
	PromptInjectionOff   = "off"   // no detection
	PromptInjectionLog   = "log"   // warn on hit but don't block (default)
	PromptInjectionBlock = "block" // block on hit
)

// AttributionConfig is the local default project/cost-center attribution (P0-3).
// The request headers X-SeasAGI-Project / X-SeasAGI-Cost-Center take precedence over the defaults here.
type AttributionConfig struct {
	DefaultProjectID  string `json:"default_project_id,omitempty"`
	DefaultCostCenter string `json:"default_cost_center,omitempty"`
}

// PricingSyncConfig controls the background model price sync. Users who want a
// fully offline client turn Enabled off; the last synced cache and the built-in
// table keep working.
type PricingSyncConfig struct {
	Enabled        bool   `json:"enabled"`
	IntervalHours  int    `json:"interval_hours"`
	URL            string `json:"url,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// SemanticCandidate is a semantic routing candidate (P1-2).
type SemanticCandidate struct {
	ID          string `json:"id"`
	Model       string `json:"model"`
	Description string `json:"description,omitempty"`
}

// SemanticRoutingConfig is the client-side local semantic routing config; disabled by default.
type SemanticRoutingConfig struct {
	Enabled             bool                `json:"enabled"`
	Alias               string              `json:"alias"` // the external model name that triggers the alias, default auto
	Endpoint            string              `json:"endpoint"`
	Model               string              `json:"model"`
	ClassifierTimeoutMS int                 `json:"classifier_timeout_ms"`
	MinConfidence       float64             `json:"min_confidence"`
	DefaultCandidate    string              `json:"default_candidate"`
	Candidates          []SemanticCandidate `json:"candidates"`
	MaxInputBytes       int                 `json:"max_input_bytes"`
}

// SecurityConfig is the gateway content governance policy (non-destructive by default: warn only + error sanitization).
type SecurityConfig struct {
	PIIMaskingEnabled     bool   `json:"pii_masking_enabled"`     // apply PII/DLP masking to request messages (disabled by default)
	PromptInjectionAction string `json:"prompt_injection_action"` // off | log | block (default log)
	ErrorSanitizeEnabled  bool   `json:"error_sanitize_enabled"`  // sanitize externally returned error messages (enabled by default)
	// GuardrailOverrides overrides handling per rule: injection / pii_dlp / response_pii → off|warn|mask|block.
	GuardrailOverrides map[string]string `json:"guardrail_overrides,omitempty"`

	// Model-level content detection (moved down from the enterprise side, P1-4); disabled by default, and no outbound call is made before enabling.
	ModelGuardrailEnabled       bool    `json:"model_guardrail_enabled"`
	ModelGuardrailAction        string  `json:"model_guardrail_action"`         // warn | block (default block)
	ModelGuardrailEndpoint      string  `json:"model_guardrail_endpoint"`       // OpenAI Chat-compatible full URL
	ModelGuardrailModel         string  `json:"model_guardrail_model"`          // classifier model name
	ModelGuardrailThreshold     float64 `json:"model_guardrail_threshold"`      // 0-1, default 0.7
	ModelGuardrailOnUnavailable string  `json:"model_guardrail_on_unavailable"` // fail_closed | allow_with_audit
	ModelGuardrailTimeoutMs     int     `json:"model_guardrail_timeout_ms"`     // default 3000
}

// ResponseCacheConfig is the client response cache config (ENH-6).
// Caches only non-streaming text chat; sensitive requests, tools, images, and audio are never cached.
type ResponseCacheConfig struct {
	Enabled    bool `json:"enabled"`
	TTLSeconds int  `json:"ttl_seconds"`
	MaxEntries int  `json:"max_entries"`
}

// MITM routing actions.
const (
	MITMActionPassThrough = "passthrough"  // no rewrite (default)
	MITMActionCombo       = "combo"        // rewrite to a Combo name
	MITMActionModel       = "model"        // rewrite to a logical model name
	MITMActionMarketAsset = "market_asset" // directly select a Token market subscription asset (grant_id)
)

// MITM rule sources: local rules (editable, pinned on top) and enterprise-issued rules (read-only, pinned at bottom).
const (
	MITMRuleSourceLocal      = "local"
	MITMRuleSourceEnterprise = "enterprise"
)

// MITM header consistency check mode:
//   - lenient (default): only record audit logs, do not block requests;
//   - strict: reject with 4xx when `Target` and `Original-Host` differ.
const (
	MITMSecurityLenient = "lenient"
	MITMSecurityStrict  = "strict"
)

// MarketGrantChannelPrefix is the virtual channel prefix for referencing a Token market asset (Grant) in a Combo step,
// in the form `grant://{grant_id}`. The resolver recognizes it as a virtual channel and forwards it via the enterprise relay.
const MarketGrantChannelPrefix = "grant://"

// Playground direct-select subscription (R2-3): the local gateway uses the following headers to forward the request to the specified Grant,
// equivalent to "MITM hitting a subscription asset", without creating a Combo first.
const (
	HeaderMarketGrant = "X-SeasAGI-Market-Grant"
	HeaderMarketRelay = "X-SeasAGI-Market-Relay"
)

// MITM source marker header: injected by the MITM proxy; the gateway uses it for "source → target" routing mapping.
const (
	HeaderMITMSource   = "X-SeasAGI-MITM"
	HeaderMITMTarget   = "X-SeasAGI-MITM-Target"
	HeaderMITMHost     = "X-SeasAGI-MITM-Original-Host"
	HeaderMITMEndpoint = "X-SeasAGI-MITM-Endpoint"
)

// MITMRoutingConfig is the routing mapping policy for MITM-intercepted requests. The default (nil / Enabled=false)
// behavior is exactly the same as when not enabled.
type MITMRoutingConfig struct {
	Enabled bool `json:"enabled"`
	// DefaultAction is the action when no rule matches: passthrough (default) | combo | model.
	DefaultAction string `json:"default_action"`
	DefaultCombo  string `json:"default_combo_name,omitempty"`
	DefaultModel  string `json:"default_model,omitempty"`
	// SecurityMode is the header consistency check mode: lenient (default, audit only) | strict (reject with 4xx).
	SecurityMode string            `json:"security_mode,omitempty"`
	Rules        []MITMRoutingRule `json:"rules,omitempty"`
}

// MITMRoutingRule is a single "source → target" mapping rule.
type MITMRoutingRule struct {
	ID           string `json:"id"`
	Enabled      bool   `json:"enabled"`
	Priority     int    `json:"priority"`                // lower wins; ties follow config order
	TargetID     string `json:"target_id,omitempty"`     // source tool; empty/`*` = any
	EndpointPath string `json:"endpoint_path,omitempty"` // path prefix; empty = any
	RequestModel string `json:"request_model,omitempty"` // request model; empty = any; supports `*` suffix wildcards
	Action       string `json:"action"`                  // combo | model | market_asset | passthrough
	ComboName    string `json:"combo_name,omitempty"`    // action=combo
	Model        string `json:"model,omitempty"`         // action=model (logical model name)
	// GrantID is used for action=market_asset: directly select a Token market subscription asset.
	GrantID string `json:"grant_id,omitempty"`
	// Constraints are request-level constraints injected with the mapping (reuses FilterCandidatesByConstraints).
	Constraints map[string]any `json:"constraints,omitempty"`
	// Source is the rule source: local (default, editable, pinned on top) | enterprise (enterprise-issued, read-only, pinned at bottom).
	Source string `json:"source,omitempty"`
}

// OptimizationScenario is a scenario config in "combo optimization":
// each scenario binds a model combo and a system prompt, and once selected it takes effect on all global requests and model combos.
type OptimizationScenario struct {
	TaskType     string `json:"task_type"`
	ComboName    string `json:"combo_name,omitempty"`
	SystemPrompt string `json:"system_prompt,omitempty"`
}

type OptimizationConfig struct {
	Mode               string `json:"mode"`
	PenaltyEnabled     bool   `json:"penalty_enabled"`
	PenaltyDecaySec    int    `json:"penalty_decay_sec"`
	HealthCheckEnabled bool   `json:"health_check_enabled"`
	HealthCheckSec     int    `json:"health_check_sec"`
	HealthMaxFailures  int    `json:"health_max_failures"`
	CooldownEnabled    bool   `json:"cooldown_enabled"`
	CooldownSec        int    `json:"cooldown_sec"`
	StickyEnabled      bool   `json:"sticky_enabled"`
	StickyTTLSec       int    `json:"sticky_ttl_sec"`
	PresetEnabled      bool   `json:"preset_enabled"`
	DefaultPreset      string `json:"default_preset"`
	// ActiveScenario is the currently globally enabled optimization scenario (an empty string means not enabled).
	ActiveScenario string                 `json:"active_scenario,omitempty"`
	Scenarios      []OptimizationScenario `json:"scenarios,omitempty"`
}

type CandidateProvider struct {
	ChannelID    string `json:"channel_id"`
	Model        string `json:"model"`
	Priority     int    `json:"priority"`
	HealthStatus string `json:"health_status,omitempty"`
}

type ModelComboStep struct {
	ChannelID                  string              `json:"channel_id,omitempty"`
	Model                      string              `json:"model"`
	StepRole                   string              `json:"step_role,omitempty"`
	Providers                  []CandidateProvider `json:"providers,omitempty"`
	Channels                   []string            `json:"channels,omitempty"`
	SelectionPolicy            string              `json:"selection_policy,omitempty"`
	AllowProviderFallback      bool                `json:"allow_provider_fallback,omitempty"`
	AllowCrossProviderFallback bool                `json:"allow_cross_provider_fallback,omitempty"`
}

type ModelCombo struct {
	ComboID       string               `json:"combo_id,omitempty"`
	Name          string               `json:"name"`
	LogicalName   string               `json:"logical_name,omitempty"`
	DisplayName   string               `json:"display_name,omitempty"`
	Description   string               `json:"description,omitempty"`
	Tags          []string             `json:"tags,omitempty"`
	Steps         []ModelComboStep     `json:"steps,omitempty"`
	Tiers         map[string]ComboTier `json:"tiers,omitempty"`
	Models        []string             `json:"models,omitempty"`
	Strategy      string               `json:"strategy"`
	StickyUses    int                  `json:"sticky_uses"`
	QuickStrategy string               `json:"quick_strategy,omitempty"`
	TaskProfile   map[string]any       `json:"task_profile,omitempty"`
	Status        string               `json:"status,omitempty"`
	Source        string               `json:"source,omitempty"`
	Version       int                  `json:"version,omitempty"`
	// Fusion strategy (strategy=fusion) config: concurrently call each step's model, then have the reviewer model synthesize the final answer.
	FusionJudgeModel      string `json:"fusion_judge_model,omitempty"`
	FusionMaxParallel     int    `json:"fusion_max_parallel,omitempty"`
	FusionSynthesisPrompt string `json:"fusion_synthesis_prompt,omitempty"`
	// MarketPriority controls the priority of grant:// market asset steps (P3-21):
	// nil/true = market first (try market assets first, fall back to own Key when exhausted); explicit false = ignore market assets, use only own Key.
	MarketPriority *bool `json:"market_priority,omitempty"`
}

// ComboTier is one complexity tier of a tiered combo (strategy="tiered"):
// a plain step chain, executed with the normal fallback semantics.
type ComboTier struct {
	Steps []ModelComboStep `json:"steps,omitempty"`
}

type RetryConfig struct {
	MaxRetries    int    `json:"max_retries"`
	InitialDelay  string `json:"initial_delay"`
	MaxDelay      string `json:"max_delay"`
	RetryableOnly bool   `json:"retryable_only"`
}

type Channel struct {
	ChannelID              string            `json:"channel_id"`
	ChannelType            string            `json:"channel_type"`
	ProviderType           string            `json:"provider_type"`
	DisplayName            string            `json:"display_name"`
	BaseURL                string            `json:"base_url"`
	Enabled                bool              `json:"enabled"`
	HealthStatus           string            `json:"health_status"`
	Source                 string            `json:"source,omitempty"` // "enterprise", "platform", ""
	ProviderSpecificConfig map[string]string `json:"provider_specific_config"`
	SupportedModalities    []string          `json:"supported_modalities,omitempty"`
	Models                 []string          `json:"models,omitempty"`
	APIKey                 string            `json:"api_key,omitempty"`
	APIKeys                []string          `json:"api_keys,omitempty"`
	RetryConfig            *RetryConfig      `json:"retry_config,omitempty"`
	Weight                 int               `json:"weight,omitempty"`             // 0=default(1); higher=more traffic in WRR
	Priority               int               `json:"priority,omitempty"`           // lower=higher priority; 0=default
	PricePerMTokens        float64           `json:"price_per_m_tokens,omitempty"` // optional per-channel price (USD per 1M output tokens); 0 = unknown, fall back to model price
	MaxConcurrent          int               `json:"max_concurrent,omitempty"`     // 0=unlimited; per-channel in-flight limit
	OAuthRefreshToken      string            `json:"oauth_refresh_token,omitempty"`
	OAuthClientID          string            `json:"oauth_client_id,omitempty"`
	OAuthClientSecret      string            `json:"oauth_client_secret,omitempty"`
	OAuthTokenURL          string            `json:"oauth_token_url,omitempty"`
	// AuthType explicitly records the credential mode (api_key / oauth / none). Persisting it is what allows stopping restoration of the old
	// refresh token from the keychain after a subscription account is turned off (P2-6).
	AuthType string `json:"auth_type,omitempty"`
}

// ChannelPublic is the channel's external whitelist DTO: it contains only the non-sensitive fields needed for display/routing,
// and no credentials (single/multiple API Keys, OAuth refresh token, client secret) are included.
// List and config export are both built through it to avoid credential leaks from missing fields in sanitizeChannel (CL-S1).
type ChannelPublic struct {
	ChannelID              string            `json:"channel_id"`
	ChannelType            string            `json:"channel_type"`
	ProviderType           string            `json:"provider_type"`
	DisplayName            string            `json:"display_name"`
	BaseURL                string            `json:"base_url"`
	Enabled                bool              `json:"enabled"`
	HealthStatus           string            `json:"health_status"`
	Source                 string            `json:"source,omitempty"`
	ProviderSpecificConfig map[string]string `json:"provider_specific_config"`
	SupportedModalities    []string          `json:"supported_modalities,omitempty"`
	Models                 []string          `json:"models,omitempty"`
	RetryConfig            *RetryConfig      `json:"retry_config,omitempty"`
	Weight                 int               `json:"weight,omitempty"`
	Priority               int               `json:"priority,omitempty"`
	MaxConcurrent          int               `json:"max_concurrent,omitempty"`
	// OAuth non-sensitive metadata: the client id and token endpoint can be shown, but the credentials themselves are never exposed.
	OAuthClientID string `json:"oauth_client_id,omitempty"`
	OAuthTokenURL string `json:"oauth_token_url,omitempty"`
	// AuthType describes the auth method used by this channel: api_key / oauth / none.
	AuthType string `json:"auth_type,omitempty"`
}

// credentialStore abstracts the system secure storage so tests can inject write failures and verify fail-closed behavior (CL-S3).
type credentialStore interface {
	SaveChannelKey(channelID, apiKey string) error
	GetChannelKey(channelID string) (string, error)
	SaveChannelKeys(channelID string, apiKeys []string) error
	GetChannelKeys(channelID string) ([]string, error)
	SaveSecret(name, value string) error
	GetSecret(name string) (string, error)
}

// keychainCredentialStore is the production implementation: delegates to the macOS keychain / environment variables.
type keychainCredentialStore struct{}

// pendingChannelSecrets holds copies of credentials to retry when keychain writes fail.
type pendingChannelSecrets struct {
	apiKey            string
	apiKeys           []string
	oauthRefreshToken string
	oauthClientSecret string
}

type Service struct {
	mu       sync.RWMutex
	config   AppConfig
	channels []Channel
	path     string
	// secrets is the secure credential store (keychain by default); tests can inject a failing implementation.
	secrets credentialStore
	// pendingSecrets records credentials whose keychain write failed, to retry on the next save (fail-closed; memory is not cleared).
	pendingSecrets map[string]pendingChannelSecrets
	// savedSecretSig records the credential signature last successfully written to the keychain per channel, to avoid rewriting the keychain on every save.
	savedSecretSig map[string]string
	// moduleConfig is the requested module switch payload, applied on top of the
	// settings-derived defaults. It is resolved state held in memory; AppConfig
	// keeps its existing shape.
	moduleConfig *ModuleConfig
	// grantStatuses caches the latest known status of Token market Grants (active/exhausted/expired/revoked),
	// for routing to map the grant:// virtual channel to real health (R2-2). Runtime state only, not persisted.
	grantStatuses map[string]string
}

type persistedState struct {
	Config   AppConfig `json:"config"`
	Channels []Channel `json:"channels"`
}

// credentialStore returns the current credential store implementation; a zero-value Service (test literal) falls back to keychain.
func (s *Service) credentialStore() credentialStore {
	if s.secrets != nil {
		return s.secrets
	}
	return keychainCredentialStore{}
}
