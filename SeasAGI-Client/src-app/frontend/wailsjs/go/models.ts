export namespace auth {
	
	export class AuthInfo {
	    is_logged_in: boolean;
	    user_id?: string;
	    email?: string;
	    last_login_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.is_logged_in = source["is_logged_in"];
	        this.user_id = source["user_id"];
	        this.email = source["email"];
	        this.last_login_at = source["last_login_at"];
	    }
	}
	export class OAuthProvider {
	    name: string;
	    client_id: string;
	
	    static createFrom(source: any = {}) {
	        return new OAuthProvider(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.client_id = source["client_id"];
	    }
	}

}

export namespace config {
	
	export class AgentResilienceConfig {
	    enabled: boolean;
	    hold_on_all_failed?: boolean;
	    max_wait_sec?: number;
	    retry_interval_ms?: number;
	    max_retry_interval_ms?: number;
	    failover_on_channel_errors?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AgentResilienceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.hold_on_all_failed = source["hold_on_all_failed"];
	        this.max_wait_sec = source["max_wait_sec"];
	        this.retry_interval_ms = source["retry_interval_ms"];
	        this.max_retry_interval_ms = source["max_retry_interval_ms"];
	        this.failover_on_channel_errors = source["failover_on_channel_errors"];
	    }
	}
	export class MarketNodeConfig {
	    node_id?: string;
	    node_url?: string;
	    transport?: string;
	    listen_port?: number;
	    models?: string[];
	    wire_protocols?: string[];
	    enabled: boolean;
	    e2e_required?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MarketNodeConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.node_url = source["node_url"];
	        this.transport = source["transport"];
	        this.listen_port = source["listen_port"];
	        this.models = source["models"];
	        this.wire_protocols = source["wire_protocols"];
	        this.enabled = source["enabled"];
	        this.e2e_required = source["e2e_required"];
	    }
	}
	export class PricingSyncConfig {
	    enabled: boolean;
	    interval_hours: number;
	    url?: string;
	    timeout_seconds?: number;
	
	    static createFrom(source: any = {}) {
	        return new PricingSyncConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.interval_hours = source["interval_hours"];
	        this.url = source["url"];
	        this.timeout_seconds = source["timeout_seconds"];
	    }
	}
	export class AttributionConfig {
	    default_project_id?: string;
	    default_cost_center?: string;
	
	    static createFrom(source: any = {}) {
	        return new AttributionConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.default_project_id = source["default_project_id"];
	        this.default_cost_center = source["default_cost_center"];
	    }
	}
	export class SemanticCandidate {
	    id: string;
	    model: string;
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new SemanticCandidate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.model = source["model"];
	        this.description = source["description"];
	    }
	}
	export class SemanticRoutingConfig {
	    enabled: boolean;
	    alias: string;
	    endpoint: string;
	    model: string;
	    classifier_timeout_ms: number;
	    min_confidence: number;
	    default_candidate: string;
	    candidates: SemanticCandidate[];
	    max_input_bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new SemanticRoutingConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.alias = source["alias"];
	        this.endpoint = source["endpoint"];
	        this.model = source["model"];
	        this.classifier_timeout_ms = source["classifier_timeout_ms"];
	        this.min_confidence = source["min_confidence"];
	        this.default_candidate = source["default_candidate"];
	        this.candidates = this.convertValues(source["candidates"], SemanticCandidate);
	        this.max_input_bytes = source["max_input_bytes"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MITMRoutingRule {
	    id: string;
	    enabled: boolean;
	    priority: number;
	    target_id?: string;
	    endpoint_path?: string;
	    request_model?: string;
	    action: string;
	    combo_name?: string;
	    model?: string;
	    grant_id?: string;
	    constraints?: Record<string, any>;
	    source?: string;
	
	    static createFrom(source: any = {}) {
	        return new MITMRoutingRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.enabled = source["enabled"];
	        this.priority = source["priority"];
	        this.target_id = source["target_id"];
	        this.endpoint_path = source["endpoint_path"];
	        this.request_model = source["request_model"];
	        this.action = source["action"];
	        this.combo_name = source["combo_name"];
	        this.model = source["model"];
	        this.grant_id = source["grant_id"];
	        this.constraints = source["constraints"];
	        this.source = source["source"];
	    }
	}
	export class MITMRoutingConfig {
	    enabled: boolean;
	    default_action: string;
	    default_combo_name?: string;
	    default_model?: string;
	    security_mode?: string;
	    rules?: MITMRoutingRule[];
	
	    static createFrom(source: any = {}) {
	        return new MITMRoutingConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.default_action = source["default_action"];
	        this.default_combo_name = source["default_combo_name"];
	        this.default_model = source["default_model"];
	        this.security_mode = source["security_mode"];
	        this.rules = this.convertValues(source["rules"], MITMRoutingRule);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ResponseCacheConfig {
	    enabled: boolean;
	    ttl_seconds: number;
	    max_entries: number;
	
	    static createFrom(source: any = {}) {
	        return new ResponseCacheConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.ttl_seconds = source["ttl_seconds"];
	        this.max_entries = source["max_entries"];
	    }
	}
	export class SecurityConfig {
	    pii_masking_enabled: boolean;
	    prompt_injection_action: string;
	    error_sanitize_enabled: boolean;
	    guardrail_overrides?: Record<string, string>;
	    model_guardrail_enabled: boolean;
	    model_guardrail_action: string;
	    model_guardrail_endpoint: string;
	    model_guardrail_model: string;
	    model_guardrail_threshold: number;
	    model_guardrail_on_unavailable: string;
	    model_guardrail_timeout_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new SecurityConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pii_masking_enabled = source["pii_masking_enabled"];
	        this.prompt_injection_action = source["prompt_injection_action"];
	        this.error_sanitize_enabled = source["error_sanitize_enabled"];
	        this.guardrail_overrides = source["guardrail_overrides"];
	        this.model_guardrail_enabled = source["model_guardrail_enabled"];
	        this.model_guardrail_action = source["model_guardrail_action"];
	        this.model_guardrail_endpoint = source["model_guardrail_endpoint"];
	        this.model_guardrail_model = source["model_guardrail_model"];
	        this.model_guardrail_threshold = source["model_guardrail_threshold"];
	        this.model_guardrail_on_unavailable = source["model_guardrail_on_unavailable"];
	        this.model_guardrail_timeout_ms = source["model_guardrail_timeout_ms"];
	    }
	}
	export class ChannelRateLimit {
	    rpm: number;
	    tpm: number;
	    min_interval_ms: number;
	    max_concurrent: number;
	
	    static createFrom(source: any = {}) {
	        return new ChannelRateLimit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rpm = source["rpm"];
	        this.tpm = source["tpm"];
	        this.min_interval_ms = source["min_interval_ms"];
	        this.max_concurrent = source["max_concurrent"];
	    }
	}
	export class RateLimitConfig {
	    enabled: boolean;
	    default_rpm: number;
	    default_tpm: number;
	    min_interval_ms: number;
	    max_concurrent: number;
	    max_wait_ms: number;
	    monthly_cost_limit_usd: number;
	    channel_overrides?: Record<string, ChannelRateLimit>;
	
	    static createFrom(source: any = {}) {
	        return new RateLimitConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.default_rpm = source["default_rpm"];
	        this.default_tpm = source["default_tpm"];
	        this.min_interval_ms = source["min_interval_ms"];
	        this.max_concurrent = source["max_concurrent"];
	        this.max_wait_ms = source["max_wait_ms"];
	        this.monthly_cost_limit_usd = source["monthly_cost_limit_usd"];
	        this.channel_overrides = this.convertValues(source["channel_overrides"], ChannelRateLimit, true);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class OptimizationScenario {
	    task_type: string;
	    combo_name?: string;
	    system_prompt?: string;
	
	    static createFrom(source: any = {}) {
	        return new OptimizationScenario(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.task_type = source["task_type"];
	        this.combo_name = source["combo_name"];
	        this.system_prompt = source["system_prompt"];
	    }
	}
	export class OptimizationConfig {
	    mode: string;
	    penalty_enabled: boolean;
	    penalty_decay_sec: number;
	    health_check_enabled: boolean;
	    health_check_sec: number;
	    health_max_failures: number;
	    cooldown_enabled: boolean;
	    cooldown_sec: number;
	    sticky_enabled: boolean;
	    sticky_ttl_sec: number;
	    preset_enabled: boolean;
	    default_preset: string;
	    active_scenario?: string;
	    scenarios?: OptimizationScenario[];
	
	    static createFrom(source: any = {}) {
	        return new OptimizationConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.penalty_enabled = source["penalty_enabled"];
	        this.penalty_decay_sec = source["penalty_decay_sec"];
	        this.health_check_enabled = source["health_check_enabled"];
	        this.health_check_sec = source["health_check_sec"];
	        this.health_max_failures = source["health_max_failures"];
	        this.cooldown_enabled = source["cooldown_enabled"];
	        this.cooldown_sec = source["cooldown_sec"];
	        this.sticky_enabled = source["sticky_enabled"];
	        this.sticky_ttl_sec = source["sticky_ttl_sec"];
	        this.preset_enabled = source["preset_enabled"];
	        this.default_preset = source["default_preset"];
	        this.active_scenario = source["active_scenario"];
	        this.scenarios = this.convertValues(source["scenarios"], OptimizationScenario);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ComboTier {
	    steps?: ModelComboStep[];
	
	    static createFrom(source: any = {}) {
	        return new ComboTier(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.steps = this.convertValues(source["steps"], ModelComboStep);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CandidateProvider {
	    channel_id: string;
	    model: string;
	    priority: number;
	    health_status?: string;
	
	    static createFrom(source: any = {}) {
	        return new CandidateProvider(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.model = source["model"];
	        this.priority = source["priority"];
	        this.health_status = source["health_status"];
	    }
	}
	export class ModelComboStep {
	    channel_id?: string;
	    model: string;
	    step_role?: string;
	    providers?: CandidateProvider[];
	    channels?: string[];
	    selection_policy?: string;
	    allow_provider_fallback?: boolean;
	    allow_cross_provider_fallback?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ModelComboStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.model = source["model"];
	        this.step_role = source["step_role"];
	        this.providers = this.convertValues(source["providers"], CandidateProvider);
	        this.channels = source["channels"];
	        this.selection_policy = source["selection_policy"];
	        this.allow_provider_fallback = source["allow_provider_fallback"];
	        this.allow_cross_provider_fallback = source["allow_cross_provider_fallback"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ModelCombo {
	    combo_id?: string;
	    name: string;
	    logical_name?: string;
	    display_name?: string;
	    description?: string;
	    tags?: string[];
	    steps?: ModelComboStep[];
	    tiers?: Record<string, ComboTier>;
	    models?: string[];
	    strategy: string;
	    sticky_uses: number;
	    quick_strategy?: string;
	    task_profile?: Record<string, any>;
	    status?: string;
	    source?: string;
	    version?: number;
	    fusion_judge_model?: string;
	    fusion_max_parallel?: number;
	    fusion_synthesis_prompt?: string;
	    market_priority?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ModelCombo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.combo_id = source["combo_id"];
	        this.name = source["name"];
	        this.logical_name = source["logical_name"];
	        this.display_name = source["display_name"];
	        this.description = source["description"];
	        this.tags = source["tags"];
	        this.steps = this.convertValues(source["steps"], ModelComboStep);
	        this.tiers = this.convertValues(source["tiers"], ComboTier, true);
	        this.models = source["models"];
	        this.strategy = source["strategy"];
	        this.sticky_uses = source["sticky_uses"];
	        this.quick_strategy = source["quick_strategy"];
	        this.task_profile = source["task_profile"];
	        this.status = source["status"];
	        this.source = source["source"];
	        this.version = source["version"];
	        this.fusion_judge_model = source["fusion_judge_model"];
	        this.fusion_max_parallel = source["fusion_max_parallel"];
	        this.fusion_synthesis_prompt = source["fusion_synthesis_prompt"];
	        this.market_priority = source["market_priority"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AppConfig {
	    listen_port: number;
	    default_model: string;
	    default_channel_id: string;
	    routing_strategy: string;
	    sticky_channel_use: number;
	    auto_launch: boolean;
	    auto_update: boolean;
	    log_retention_days: number;
	    analytics_enabled: boolean;
	    locale: string;
	    rtk_enabled: boolean;
	    rtk_max_output_chars: number;
	    context_compact_enabled: boolean;
	    context_compact_max_tokens: number;
	    context_compact_user_tokens: number;
	    context_compact_tool_tokens: number;
	    caveman_enabled: boolean;
	    caveman_style: string;
	    tls_fingerprint_profile?: string;
	    model_combos?: ModelCombo[];
	    combo_templates?: ModelCombo[];
	    optimizations?: OptimizationConfig;
	    platform_api_base_url?: string;
	    default_combo_name?: string;
	    rate_limit?: RateLimitConfig;
	    security?: SecurityConfig;
	    response_cache?: ResponseCacheConfig;
	    mitm_routing?: MITMRoutingConfig;
	    semantic_routing?: SemanticRoutingConfig;
	    attribution?: AttributionConfig;
	    pricing_sync?: PricingSyncConfig;
	    selected_grant_id?: string;
	    selected_grant_relay_url?: string;
	    device_id?: string;
	    grant_fallback_to_byok?: boolean;
	    agent_resilience?: AgentResilienceConfig;
	    market_node?: MarketNodeConfig;
	    plugin_enabled?: Record<string, boolean>;
	    budget_guard_block?: boolean;
	    webhook_notify_url?: string;
	
	    static createFrom(source: any = {}) {
	        return new AppConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.listen_port = source["listen_port"];
	        this.default_model = source["default_model"];
	        this.default_channel_id = source["default_channel_id"];
	        this.routing_strategy = source["routing_strategy"];
	        this.sticky_channel_use = source["sticky_channel_use"];
	        this.auto_launch = source["auto_launch"];
	        this.auto_update = source["auto_update"];
	        this.log_retention_days = source["log_retention_days"];
	        this.analytics_enabled = source["analytics_enabled"];
	        this.locale = source["locale"];
	        this.rtk_enabled = source["rtk_enabled"];
	        this.rtk_max_output_chars = source["rtk_max_output_chars"];
	        this.context_compact_enabled = source["context_compact_enabled"];
	        this.context_compact_max_tokens = source["context_compact_max_tokens"];
	        this.context_compact_user_tokens = source["context_compact_user_tokens"];
	        this.context_compact_tool_tokens = source["context_compact_tool_tokens"];
	        this.caveman_enabled = source["caveman_enabled"];
	        this.caveman_style = source["caveman_style"];
	        this.tls_fingerprint_profile = source["tls_fingerprint_profile"];
	        this.model_combos = this.convertValues(source["model_combos"], ModelCombo);
	        this.combo_templates = this.convertValues(source["combo_templates"], ModelCombo);
	        this.optimizations = this.convertValues(source["optimizations"], OptimizationConfig);
	        this.platform_api_base_url = source["platform_api_base_url"];
	        this.default_combo_name = source["default_combo_name"];
	        this.rate_limit = this.convertValues(source["rate_limit"], RateLimitConfig);
	        this.security = this.convertValues(source["security"], SecurityConfig);
	        this.response_cache = this.convertValues(source["response_cache"], ResponseCacheConfig);
	        this.mitm_routing = this.convertValues(source["mitm_routing"], MITMRoutingConfig);
	        this.semantic_routing = this.convertValues(source["semantic_routing"], SemanticRoutingConfig);
	        this.attribution = this.convertValues(source["attribution"], AttributionConfig);
	        this.pricing_sync = this.convertValues(source["pricing_sync"], PricingSyncConfig);
	        this.selected_grant_id = source["selected_grant_id"];
	        this.selected_grant_relay_url = source["selected_grant_relay_url"];
	        this.device_id = source["device_id"];
	        this.grant_fallback_to_byok = source["grant_fallback_to_byok"];
	        this.agent_resilience = this.convertValues(source["agent_resilience"], AgentResilienceConfig);
	        this.market_node = this.convertValues(source["market_node"], MarketNodeConfig);
	        this.plugin_enabled = source["plugin_enabled"];
	        this.budget_guard_block = source["budget_guard_block"];
	        this.webhook_notify_url = source["webhook_notify_url"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class RetryConfig {
	    max_retries: number;
	    initial_delay: string;
	    max_delay: string;
	    retryable_only: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RetryConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.max_retries = source["max_retries"];
	        this.initial_delay = source["initial_delay"];
	        this.max_delay = source["max_delay"];
	        this.retryable_only = source["retryable_only"];
	    }
	}
	export class Channel {
	    channel_id: string;
	    channel_type: string;
	    provider_type: string;
	    display_name: string;
	    base_url: string;
	    enabled: boolean;
	    health_status: string;
	    source?: string;
	    provider_specific_config: Record<string, string>;
	    supported_modalities?: string[];
	    models?: string[];
	    api_key?: string;
	    api_keys?: string[];
	    retry_config?: RetryConfig;
	    weight?: number;
	    priority?: number;
	    price_per_m_tokens?: number;
	    max_concurrent?: number;
	    oauth_refresh_token?: string;
	    oauth_client_id?: string;
	    oauth_client_secret?: string;
	    oauth_token_url?: string;
	    auth_type?: string;
	
	    static createFrom(source: any = {}) {
	        return new Channel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.channel_type = source["channel_type"];
	        this.provider_type = source["provider_type"];
	        this.display_name = source["display_name"];
	        this.base_url = source["base_url"];
	        this.enabled = source["enabled"];
	        this.health_status = source["health_status"];
	        this.source = source["source"];
	        this.provider_specific_config = source["provider_specific_config"];
	        this.supported_modalities = source["supported_modalities"];
	        this.models = source["models"];
	        this.api_key = source["api_key"];
	        this.api_keys = source["api_keys"];
	        this.retry_config = this.convertValues(source["retry_config"], RetryConfig);
	        this.weight = source["weight"];
	        this.priority = source["priority"];
	        this.price_per_m_tokens = source["price_per_m_tokens"];
	        this.max_concurrent = source["max_concurrent"];
	        this.oauth_refresh_token = source["oauth_refresh_token"];
	        this.oauth_client_id = source["oauth_client_id"];
	        this.oauth_client_secret = source["oauth_client_secret"];
	        this.oauth_token_url = source["oauth_token_url"];
	        this.auth_type = source["auth_type"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	
	
	
	
	
	
	
	
	
	
	
	
	

}

export namespace discovery {
	
	export class DiscoveredModel {
	    channel_id: string;
	    model_id: string;
	    model_name: string;
	    discovered_at: string;
	
	    static createFrom(source: any = {}) {
	        return new DiscoveredModel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.model_id = source["model_id"];
	        this.model_name = source["model_name"];
	        this.discovered_at = source["discovered_at"];
	    }
	}

}

export namespace doctor {
	
	export class Result {
	    name: string;
	    status: string;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.status = source["status"];
	        this.detail = source["detail"];
	    }
	}
	export class Report {
	    results: Result[];
	    worst: string;
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.results = this.convertValues(source["results"], Result);
	        this.worst = source["worst"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace entitlement {
	
	export class Snapshot {
	    user_id?: string;
	    tenant_id?: string;
	    plan_id: string;
	    capabilities: string[];
	    models: string[];
	    expires_at: string;
	    signed: boolean;
	    verified: boolean;
	    source: string;
	    updated_at: string;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.user_id = source["user_id"];
	        this.tenant_id = source["tenant_id"];
	        this.plan_id = source["plan_id"];
	        this.capabilities = source["capabilities"];
	        this.models = source["models"];
	        this.expires_at = source["expires_at"];
	        this.signed = source["signed"];
	        this.verified = source["verified"];
	        this.source = source["source"];
	        this.updated_at = source["updated_at"];
	    }
	}

}

export namespace factbase {
	
	export class Fact {
	    project: string;
	    kind: string;
	    text: string;
	    evidence: number;
	    sessions: number;
	    // Go type: time
	    first_seen: any;
	    // Go type: time
	    last_seen: any;
	
	    static createFrom(source: any = {}) {
	        return new Fact(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project = source["project"];
	        this.kind = source["kind"];
	        this.text = source["text"];
	        this.evidence = source["evidence"];
	        this.sessions = source["sessions"];
	        this.first_seen = this.convertValues(source["first_seen"], null);
	        this.last_seen = this.convertValues(source["last_seen"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace gateway {
	
	export class ResponseCacheStats {
	    enabled: boolean;
	    hit_count: number;
	    miss_count: number;
	    hit_rate: number;
	    saved_tokens: number;
	    saved_cost_micro: number;
	    entries: number;
	
	    static createFrom(source: any = {}) {
	        return new ResponseCacheStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.hit_count = source["hit_count"];
	        this.miss_count = source["miss_count"];
	        this.hit_rate = source["hit_rate"];
	        this.saved_tokens = source["saved_tokens"];
	        this.saved_cost_micro = source["saved_cost_micro"];
	        this.entries = source["entries"];
	    }
	}

}

export namespace livetrace {
	
	export class Usage {
	    input_tokens: number;
	    output_tokens: number;
	
	    static createFrom(source: any = {}) {
	        return new Usage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	    }
	}
	export class Step {
	    round: number;
	    channel_id: string;
	    upstream_model: string;
	    target_protocol?: string;
	    step_role?: string;
	    within_step?: boolean;
	    status: string;
	    error?: string;
	    started_at: string;
	    latency_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new Step(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.round = source["round"];
	        this.channel_id = source["channel_id"];
	        this.upstream_model = source["upstream_model"];
	        this.target_protocol = source["target_protocol"];
	        this.step_role = source["step_role"];
	        this.within_step = source["within_step"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.started_at = source["started_at"];
	        this.latency_ms = source["latency_ms"];
	    }
	}
	export class Snapshot {
	    request_id: string;
	    seq: number;
	    status: string;
	    started_at: string;
	    updated_at: string;
	    logical_model: string;
	    requested_model?: string;
	    source_protocol: string;
	    target_protocol?: string;
	    mitm_target?: string;
	    stream: boolean;
	    round: number;
	    sending: boolean;
	    channel_id?: string;
	    upstream_model?: string;
	    route_steps: Step[];
	    ttft_ms: number;
	    duration_ms: number;
	    output_chunks: number;
	    http_status?: number;
	    usage?: Usage;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new Snapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.request_id = source["request_id"];
	        this.seq = source["seq"];
	        this.status = source["status"];
	        this.started_at = source["started_at"];
	        this.updated_at = source["updated_at"];
	        this.logical_model = source["logical_model"];
	        this.requested_model = source["requested_model"];
	        this.source_protocol = source["source_protocol"];
	        this.target_protocol = source["target_protocol"];
	        this.mitm_target = source["mitm_target"];
	        this.stream = source["stream"];
	        this.round = source["round"];
	        this.sending = source["sending"];
	        this.channel_id = source["channel_id"];
	        this.upstream_model = source["upstream_model"];
	        this.route_steps = this.convertValues(source["route_steps"], Step);
	        this.ttft_ms = source["ttft_ms"];
	        this.duration_ms = source["duration_ms"];
	        this.output_chunks = source["output_chunks"];
	        this.http_status = source["http_status"];
	        this.usage = this.convertValues(source["usage"], Usage);
	        this.error = source["error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	

}

export namespace logging {
	
	export class LogRotator {
	
	
	    static createFrom(source: any = {}) {
	        return new LogRotator(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace logs {
	
	export class RouteStep {
	    channel_id: string;
	    upstream_model: string;
	    status: string;
	    error?: string;
	    step_role?: string;
	    within_step?: boolean;
	    latency_ms?: number;
	    max_price?: number;
	    max_latency_ms?: number;
	
	    static createFrom(source: any = {}) {
	        return new RouteStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.upstream_model = source["upstream_model"];
	        this.status = source["status"];
	        this.error = source["error"];
	        this.step_role = source["step_role"];
	        this.within_step = source["within_step"];
	        this.latency_ms = source["latency_ms"];
	        this.max_price = source["max_price"];
	        this.max_latency_ms = source["max_latency_ms"];
	    }
	}
	export class RequestLog {
	    request_id: string;
	    created_at: string;
	    logical_model_name: string;
	    channel_id: string;
	    upstream_model: string;
	    route_trace: string;
	    route_steps?: RouteStep[];
	    status: string;
	    duration_ms: number;
	    http_status: number;
	    ttft_ms: number;
	    input_tokens: number;
	    output_tokens: number;
	    error_code?: string;
	    error_message?: string;
	    applied_constraints?: string;
	    intent_scenario?: string;
	    mitm_target?: string;
	    mitm_rule_id?: string;
	    requested_model?: string;
	    resolved_target?: string;
	    mitm_header_mismatch?: boolean;
	    request_payload?: string;
	    prev_hash?: string;
	    hash?: string;
	
	    static createFrom(source: any = {}) {
	        return new RequestLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.request_id = source["request_id"];
	        this.created_at = source["created_at"];
	        this.logical_model_name = source["logical_model_name"];
	        this.channel_id = source["channel_id"];
	        this.upstream_model = source["upstream_model"];
	        this.route_trace = source["route_trace"];
	        this.route_steps = this.convertValues(source["route_steps"], RouteStep);
	        this.status = source["status"];
	        this.duration_ms = source["duration_ms"];
	        this.http_status = source["http_status"];
	        this.ttft_ms = source["ttft_ms"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.error_code = source["error_code"];
	        this.error_message = source["error_message"];
	        this.applied_constraints = source["applied_constraints"];
	        this.intent_scenario = source["intent_scenario"];
	        this.mitm_target = source["mitm_target"];
	        this.mitm_rule_id = source["mitm_rule_id"];
	        this.requested_model = source["requested_model"];
	        this.resolved_target = source["resolved_target"];
	        this.mitm_header_mismatch = source["mitm_header_mismatch"];
	        this.request_payload = source["request_payload"];
	        this.prev_hash = source["prev_hash"];
	        this.hash = source["hash"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class ClientMessage {
	    id: string;
	    kind: string;
	    title: string;
	    body: string;
	    link_url?: string;
	    created_at: string;
	    expires_at?: string;
	    delivered_at?: string;
	    read_at?: string;
	    dismissed_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new ClientMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.title = source["title"];
	        this.body = source["body"];
	        this.link_url = source["link_url"];
	        this.created_at = source["created_at"];
	        this.expires_at = source["expires_at"];
	        this.delivered_at = source["delivered_at"];
	        this.read_at = source["read_at"];
	        this.dismissed_at = source["dismissed_at"];
	    }
	}
	export class FreeChannelsResult {
	    logged_in: boolean;
	    channels: any[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new FreeChannelsResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.logged_in = source["logged_in"];
	        this.channels = source["channels"];
	        this.error = source["error"];
	    }
	}
	export class PlaygroundOptions {
	    system_prompt?: string;
	    temperature?: number;
	    max_tokens?: number;
	
	    static createFrom(source: any = {}) {
	        return new PlaygroundOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.system_prompt = source["system_prompt"];
	        this.temperature = source["temperature"];
	        this.max_tokens = source["max_tokens"];
	    }
	}
	export class ReconcileRequest {
	    csv: string;
	    amount_tolerance_usd: number;
	    ratio_tolerance: number;
	    date_from: string;
	    date_to: string;
	    mapping: reconciliation.ColumnMapping;
	
	    static createFrom(source: any = {}) {
	        return new ReconcileRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.csv = source["csv"];
	        this.amount_tolerance_usd = source["amount_tolerance_usd"];
	        this.ratio_tolerance = source["ratio_tolerance"];
	        this.date_from = source["date_from"];
	        this.date_to = source["date_to"];
	        this.mapping = this.convertValues(source["mapping"], reconciliation.ColumnMapping);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace mcp {
	
	export class MCPServer {
	    name: string;
	    command: string;
	    args?: string[];
	    env?: Record<string, string>;
	    transport: string;
	    url?: string;
	    enabled: boolean;
	    apps: string[];
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.env = source["env"];
	        this.transport = source["transport"];
	        this.url = source["url"];
	        this.enabled = source["enabled"];
	        this.apps = source["apps"];
	        this.description = source["description"];
	    }
	}
	export class ToolCallRecord {
	    server: string;
	    tool: string;
	    duration_ms: number;
	    success: boolean;
	    error?: string;
	    timestamp: number;
	
	    static createFrom(source: any = {}) {
	        return new ToolCallRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server = source["server"];
	        this.tool = source["tool"];
	        this.duration_ms = source["duration_ms"];
	        this.success = source["success"];
	        this.error = source["error"];
	        this.timestamp = source["timestamp"];
	    }
	}

}

export namespace mitm {
	
	export class Manager {
	
	
	    static createFrom(source: any = {}) {
	        return new Manager(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace presets {
	
	export class ProviderPreset {
	    name: string;
	    provider_type: string;
	    base_url: string;
	    display_name: string;
	    region?: string;
	    category: string;
	    models?: string[];
	    extra_config?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new ProviderPreset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.provider_type = source["provider_type"];
	        this.base_url = source["base_url"];
	        this.display_name = source["display_name"];
	        this.region = source["region"];
	        this.category = source["category"];
	        this.models = source["models"];
	        this.extra_config = source["extra_config"];
	    }
	}

}

export namespace prompts {
	
	export class PromptPreset {
	    name: string;
	    content: string;
	    target_app: string;
	    is_default: boolean;
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new PromptPreset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.content = source["content"];
	        this.target_app = source["target_app"];
	        this.is_default = source["is_default"];
	        this.description = source["description"];
	    }
	}

}

export namespace providers {
	
	export class OAuthTokenStatus {
	    channel_id: string;
	    mode: string;
	    cached: boolean;
	    // Go type: time
	    expires_at?: any;
	    expires_in_sec: number;
	    needs_refresh: boolean;
	    // Go type: time
	    last_refresh_at?: any;
	    // Go type: time
	    last_attempt_at?: any;
	    last_error?: string;
	
	    static createFrom(source: any = {}) {
	        return new OAuthTokenStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.mode = source["mode"];
	        this.cached = source["cached"];
	        this.expires_at = this.convertValues(source["expires_at"], null);
	        this.expires_in_sec = source["expires_in_sec"];
	        this.needs_refresh = source["needs_refresh"];
	        this.last_refresh_at = this.convertValues(source["last_refresh_at"], null);
	        this.last_attempt_at = this.convertValues(source["last_attempt_at"], null);
	        this.last_error = source["last_error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SubscriptionUsageWindow {
	    utilization: number;
	    resets_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new SubscriptionUsageWindow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.utilization = source["utilization"];
	        this.resets_at = source["resets_at"];
	    }
	}
	export class SubscriptionUsage {
	    five_hour?: SubscriptionUsageWindow;
	    seven_day?: SubscriptionUsageWindow;
	    seven_day_sonnet?: SubscriptionUsageWindow;
	    seven_day_fable?: SubscriptionUsageWindow;
	    // Go type: time
	    fetched_at: any;
	
	    static createFrom(source: any = {}) {
	        return new SubscriptionUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.five_hour = this.convertValues(source["five_hour"], SubscriptionUsageWindow);
	        this.seven_day = this.convertValues(source["seven_day"], SubscriptionUsageWindow);
	        this.seven_day_sonnet = this.convertValues(source["seven_day_sonnet"], SubscriptionUsageWindow);
	        this.seven_day_fable = this.convertValues(source["seven_day_fable"], SubscriptionUsageWindow);
	        this.fetched_at = this.convertValues(source["fetched_at"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace reconciliation {
	
	export class ColumnMapping {
	    date: string;
	    model: string;
	    input_tokens: string;
	    output_tokens: string;
	    amount: string;
	    currency: string;
	    request_id: string;
	    provider: string;
	
	    static createFrom(source: any = {}) {
	        return new ColumnMapping(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.model = source["model"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.amount = source["amount"];
	        this.currency = source["currency"];
	        this.request_id = source["request_id"];
	        this.provider = source["provider"];
	    }
	}
	export class Entry {
	    date: string;
	    model: string;
	    status: string;
	    bill_input_tokens: number;
	    bill_output_tokens: number;
	    local_input_tokens: number;
	    local_output_tokens: number;
	    bill_cost_micro: number;
	    local_cost_micro: number;
	    diff_micro: number;
	    note?: string;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.model = source["model"];
	        this.status = source["status"];
	        this.bill_input_tokens = source["bill_input_tokens"];
	        this.bill_output_tokens = source["bill_output_tokens"];
	        this.local_input_tokens = source["local_input_tokens"];
	        this.local_output_tokens = source["local_output_tokens"];
	        this.bill_cost_micro = source["bill_cost_micro"];
	        this.local_cost_micro = source["local_cost_micro"];
	        this.diff_micro = source["diff_micro"];
	        this.note = source["note"];
	    }
	}
	export class Summary {
	    matched: number;
	    provider_only: number;
	    local_only: number;
	    amount_mismatch: number;
	
	    static createFrom(source: any = {}) {
	        return new Summary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.matched = source["matched"];
	        this.provider_only = source["provider_only"];
	        this.local_only = source["local_only"];
	        this.amount_mismatch = source["amount_mismatch"];
	    }
	}
	export class Rule {
	    amount_tolerance_micro: number;
	    ratio_tolerance: number;
	    date_from?: string;
	    date_to?: string;
	
	    static createFrom(source: any = {}) {
	        return new Rule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.amount_tolerance_micro = source["amount_tolerance_micro"];
	        this.ratio_tolerance = source["ratio_tolerance"];
	        this.date_from = source["date_from"];
	        this.date_to = source["date_to"];
	    }
	}
	export class Report {
	    generated_at: string;
	    rule: Rule;
	    summary: Summary;
	    entries: Entry[];
	    bill_cost_micro: number;
	    local_cost_micro: number;
	    diff_micro: number;
	    warnings?: string[];
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generated_at = source["generated_at"];
	        this.rule = this.convertValues(source["rule"], Rule);
	        this.summary = this.convertValues(source["summary"], Summary);
	        this.entries = this.convertValues(source["entries"], Entry);
	        this.bill_cost_micro = source["bill_cost_micro"];
	        this.local_cost_micro = source["local_cost_micro"];
	        this.diff_micro = source["diff_micro"];
	        this.warnings = source["warnings"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	

}

export namespace routerbench {
	
	export class Run {
	    id: string;
	    created_at: string;
	    strategy: string;
	    model: string;
	    tasks: number;
	    success: number;
	    failed: number;
	    success_rate: number;
	    avg_latency_ms: number;
	    total_tokens: number;
	    estimated_cost_usd: number;
	    fallbacks: number;
	    tasks_per_minute: number;
	
	    static createFrom(source: any = {}) {
	        return new Run(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.created_at = source["created_at"];
	        this.strategy = source["strategy"];
	        this.model = source["model"];
	        this.tasks = source["tasks"];
	        this.success = source["success"];
	        this.failed = source["failed"];
	        this.success_rate = source["success_rate"];
	        this.avg_latency_ms = source["avg_latency_ms"];
	        this.total_tokens = source["total_tokens"];
	        this.estimated_cost_usd = source["estimated_cost_usd"];
	        this.fallbacks = source["fallbacks"];
	        this.tasks_per_minute = source["tasks_per_minute"];
	    }
	}
	export class Task {
	    id: string;
	    title: string;
	    prompt: string;
	    expect_contains: string[];
	    task_type: string;
	
	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.prompt = source["prompt"];
	        this.expect_contains = source["expect_contains"];
	        this.task_type = source["task_type"];
	    }
	}

}

export namespace security {
	
	export class Finding {
	    rule: string;
	    hook: string;
	    stage: string;
	    severity: string;
	    mode: string;
	    count: number;
	    sample?: string;
	    at: number;
	
	    static createFrom(source: any = {}) {
	        return new Finding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rule = source["rule"];
	        this.hook = source["hook"];
	        this.stage = source["stage"];
	        this.severity = source["severity"];
	        this.mode = source["mode"];
	        this.count = source["count"];
	        this.sample = source["sample"];
	        this.at = source["at"];
	    }
	}

}

export namespace sessions {
	
	export class Message {
	    role: string;
	    content: string;
	    // Go type: time
	    timestamp: any;
	    model?: string;
	
	    static createFrom(source: any = {}) {
	        return new Message(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.role = source["role"];
	        this.content = source["content"];
	        this.timestamp = this.convertValues(source["timestamp"], null);
	        this.model = source["model"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Session {
	    id: string;
	    app: string;
	    title: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    updated_at: any;
	    model?: string;
	    message_count: number;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new Session(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.app = source["app"];
	        this.title = source["title"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.updated_at = this.convertValues(source["updated_at"], null);
	        this.model = source["model"];
	        this.message_count = source["message_count"];
	        this.path = source["path"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace skills {
	
	export class Skill {
	    name: string;
	    source: string;
	    source_url?: string;
	    install_path: string;
	    install_type: string;
	    description?: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Skill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.source = source["source"];
	        this.source_url = source["source_url"];
	        this.install_path = source["install_path"];
	        this.install_type = source["install_type"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	    }
	}

}

export namespace summary {
	
	export class ChannelHealth {
	    channel_id: string;
	    status: string;
	    samples: number;
	    success_rate: number;
	    rate_limit_rate: number;
	    avg_duration_ms: number;
	    last_seen_at: string;
	
	    static createFrom(source: any = {}) {
	        return new ChannelHealth(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel_id = source["channel_id"];
	        this.status = source["status"];
	        this.samples = source["samples"];
	        this.success_rate = source["success_rate"];
	        this.rate_limit_rate = source["rate_limit_rate"];
	        this.avg_duration_ms = source["avg_duration_ms"];
	        this.last_seen_at = source["last_seen_at"];
	    }
	}
	export class CountedItem {
	    name: string;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new CountedItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.count = source["count"];
	    }
	}
	export class PreferenceProfile {
	    top_models: CountedItem[];
	    top_scenarios: CountedItem[];
	    scenario_picks: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new PreferenceProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.top_models = this.convertValues(source["top_models"], CountedItem);
	        this.top_scenarios = this.convertValues(source["top_scenarios"], CountedItem);
	        this.scenario_picks = source["scenario_picks"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Summary {
	    // Go type: time
	    generated_at: any;
	    evidence_samples: number;
	    channels: ChannelHealth[];
	    preferences: PreferenceProfile;
	
	    static createFrom(source: any = {}) {
	        return new Summary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generated_at = this.convertValues(source["generated_at"], null);
	        this.evidence_samples = source["evidence_samples"];
	        this.channels = this.convertValues(source["channels"], ChannelHealth);
	        this.preferences = this.convertValues(source["preferences"], PreferenceProfile);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace sync {
	
	export class SyncConfig {
	    provider: string;
	    remote_path: string;
	    webdav_url?: string;
	    username?: string;
	    password?: string;
	    auto_sync: boolean;
	    interval: number;
	
	    static createFrom(source: any = {}) {
	        return new SyncConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.provider = source["provider"];
	        this.remote_path = source["remote_path"];
	        this.webdav_url = source["webdav_url"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.auto_sync = source["auto_sync"];
	        this.interval = source["interval"];
	    }
	}
	export class SyncStatus {
	    last_sync_time: string;
	    status: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new SyncStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.last_sync_time = source["last_sync_time"];
	        this.status = source["status"];
	        this.error = source["error"];
	    }
	}

}

export namespace toolsetup {
	
	export class RevertResult {
	    tool: string;
	    configPath: string;
	    reverted: boolean;
	    skipped: boolean;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new RevertResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tool = source["tool"];
	        this.configPath = source["configPath"];
	        this.reverted = source["reverted"];
	        this.skipped = source["skipped"];
	        this.error = source["error"];
	    }
	}
	export class Status {
	    tool: string;
	    strategy: string;
	    writable: boolean;
	    configPath: string;
	    exists: boolean;
	    connected: boolean;
	    drifted: boolean;
	    backupPath?: string;
	    language: string;
	    configSnippet: string;
	    envSnippet?: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tool = source["tool"];
	        this.strategy = source["strategy"];
	        this.writable = source["writable"];
	        this.configPath = source["configPath"];
	        this.exists = source["exists"];
	        this.connected = source["connected"];
	        this.drifted = source["drifted"];
	        this.backupPath = source["backupPath"];
	        this.language = source["language"];
	        this.configSnippet = source["configSnippet"];
	        this.envSnippet = source["envSnippet"];
	    }
	}

}

export namespace usage {
	
	export class AgentUsage {
	    agent_id: string;
	    session_id: string;
	    requests: number;
	    input_tokens: number;
	    output_tokens: number;
	    cost_micro: number;
	    cost_usd: number;
	
	    static createFrom(source: any = {}) {
	        return new AgentUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent_id = source["agent_id"];
	        this.session_id = source["session_id"];
	        this.requests = source["requests"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.cost_micro = source["cost_micro"];
	        this.cost_usd = source["cost_usd"];
	    }
	}
	export class ChannelUsage {
	    requests: number;
	    input_tokens: number;
	    output_tokens: number;
	    cost_micro: number;
	    cost_usd: number;
	
	    static createFrom(source: any = {}) {
	        return new ChannelUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.requests = source["requests"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.cost_micro = source["cost_micro"];
	        this.cost_usd = source["cost_usd"];
	    }
	}
	export class DailyUsage {
	    date: string;
	    total_requests: number;
	    total_input_tokens: number;
	    total_output_tokens: number;
	    total_cost_micro: number;
	    total_cost_usd: number;
	    by_channel: Record<string, ChannelUsage>;
	
	    static createFrom(source: any = {}) {
	        return new DailyUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.date = source["date"];
	        this.total_requests = source["total_requests"];
	        this.total_input_tokens = source["total_input_tokens"];
	        this.total_output_tokens = source["total_output_tokens"];
	        this.total_cost_micro = source["total_cost_micro"];
	        this.total_cost_usd = source["total_cost_usd"];
	        this.by_channel = this.convertValues(source["by_channel"], ChannelUsage, true);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ModelPricing {
	    model: string;
	    input_micro_per_1m: number;
	    output_micro_per_1m: number;
	    cache_read_micro_per_1m?: number;
	    cache_write_5m_micro_per_1m?: number;
	    cache_write_1h_micro_per_1m?: number;
	    image_micro_per_1m?: number;
	    audio_micro_per_1m?: number;
	    reasoning_micro_per_1m?: number;
	    request_fixed_micro?: number;
	
	    static createFrom(source: any = {}) {
	        return new ModelPricing(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.input_micro_per_1m = source["input_micro_per_1m"];
	        this.output_micro_per_1m = source["output_micro_per_1m"];
	        this.cache_read_micro_per_1m = source["cache_read_micro_per_1m"];
	        this.cache_write_5m_micro_per_1m = source["cache_write_5m_micro_per_1m"];
	        this.cache_write_1h_micro_per_1m = source["cache_write_1h_micro_per_1m"];
	        this.image_micro_per_1m = source["image_micro_per_1m"];
	        this.audio_micro_per_1m = source["audio_micro_per_1m"];
	        this.reasoning_micro_per_1m = source["reasoning_micro_per_1m"];
	        this.request_fixed_micro = source["request_fixed_micro"];
	    }
	}
	export class PriceEvidence {
	    model: string;
	    source: string;
	    version: string;
	    currency: string;
	    unit: string;
	    price: ModelPricing;
	    cost_micro: number;
	    layer?: string;
	    catalog_version?: string;
	    shadow_price?: ModelPricing;
	    shadow_cost_micro?: number;
	    shadow_delta_micro?: number;
	
	    static createFrom(source: any = {}) {
	        return new PriceEvidence(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.source = source["source"];
	        this.version = source["version"];
	        this.currency = source["currency"];
	        this.unit = source["unit"];
	        this.price = this.convertValues(source["price"], ModelPricing);
	        this.cost_micro = source["cost_micro"];
	        this.layer = source["layer"];
	        this.catalog_version = source["catalog_version"];
	        this.shadow_price = this.convertValues(source["shadow_price"], ModelPricing);
	        this.shadow_cost_micro = source["shadow_cost_micro"];
	        this.shadow_delta_micro = source["shadow_delta_micro"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PricingSyncStatus {
	    auto_sync_enabled: boolean;
	    interval_hours: number;
	    source: string;
	    source_url: string;
	    last_updated_at?: string;
	    last_attempt_at?: string;
	    last_error?: string;
	    next_sync_at?: string;
	    syncing: boolean;
	    online_model_count: number;
	    static_model_count: number;
	    override_model_count: number;
	
	    static createFrom(source: any = {}) {
	        return new PricingSyncStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.auto_sync_enabled = source["auto_sync_enabled"];
	        this.interval_hours = source["interval_hours"];
	        this.source = source["source"];
	        this.source_url = source["source_url"];
	        this.last_updated_at = source["last_updated_at"];
	        this.last_attempt_at = source["last_attempt_at"];
	        this.last_error = source["last_error"];
	        this.next_sync_at = source["next_sync_at"];
	        this.syncing = source["syncing"];
	        this.online_model_count = source["online_model_count"];
	        this.static_model_count = source["static_model_count"];
	        this.override_model_count = source["override_model_count"];
	    }
	}
	export class ProjectUsage {
	    project_id: string;
	    cost_center: string;
	    requests: number;
	    input_tokens: number;
	    output_tokens: number;
	    cost_micro: number;
	    cost_usd: number;
	
	    static createFrom(source: any = {}) {
	        return new ProjectUsage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project_id = source["project_id"];
	        this.cost_center = source["cost_center"];
	        this.requests = source["requests"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.cost_micro = source["cost_micro"];
	        this.cost_usd = source["cost_usd"];
	    }
	}
	export class UsageRecord {
	    timestamp: string;
	    channel_id: string;
	    channel_name: string;
	    model: string;
	    request_count: number;
	    input_tokens: number;
	    output_tokens: number;
	    cost_micro: number;
	    cost_usd: number;
	    cost_estimated?: boolean;
	    billing_skipped?: boolean;
	    pricing_status?: string;
	    unpriced_tokens?: number;
	    cache_unknown_tokens?: number;
	    cache_read_tokens?: number;
	    cache_write_tokens?: number;
	    cache_write_5m_tokens?: number;
	    cache_write_1h_tokens?: number;
	    uncached_input_tokens?: number;
	    reasoning_tokens?: number;
	    non_reasoning_output?: number;
	    unclassified_tokens?: number;
	    image_tokens?: number;
	    audio_tokens?: number;
	    token_quality?: string;
	    ttft_ms?: number;
	    latency_ms?: number;
	    service_tier?: string;
	    rate_limit_remaining?: number;
	    rate_limit_limit?: number;
	    rate_limit_reset?: number;
	    agent_id?: string;
	    session_id?: string;
	    price_evidence?: PriceEvidence;
	    project_id?: string;
	    cost_center?: string;
	
	    static createFrom(source: any = {}) {
	        return new UsageRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.timestamp = source["timestamp"];
	        this.channel_id = source["channel_id"];
	        this.channel_name = source["channel_name"];
	        this.model = source["model"];
	        this.request_count = source["request_count"];
	        this.input_tokens = source["input_tokens"];
	        this.output_tokens = source["output_tokens"];
	        this.cost_micro = source["cost_micro"];
	        this.cost_usd = source["cost_usd"];
	        this.cost_estimated = source["cost_estimated"];
	        this.billing_skipped = source["billing_skipped"];
	        this.pricing_status = source["pricing_status"];
	        this.unpriced_tokens = source["unpriced_tokens"];
	        this.cache_unknown_tokens = source["cache_unknown_tokens"];
	        this.cache_read_tokens = source["cache_read_tokens"];
	        this.cache_write_tokens = source["cache_write_tokens"];
	        this.cache_write_5m_tokens = source["cache_write_5m_tokens"];
	        this.cache_write_1h_tokens = source["cache_write_1h_tokens"];
	        this.uncached_input_tokens = source["uncached_input_tokens"];
	        this.reasoning_tokens = source["reasoning_tokens"];
	        this.non_reasoning_output = source["non_reasoning_output"];
	        this.unclassified_tokens = source["unclassified_tokens"];
	        this.image_tokens = source["image_tokens"];
	        this.audio_tokens = source["audio_tokens"];
	        this.token_quality = source["token_quality"];
	        this.ttft_ms = source["ttft_ms"];
	        this.latency_ms = source["latency_ms"];
	        this.service_tier = source["service_tier"];
	        this.rate_limit_remaining = source["rate_limit_remaining"];
	        this.rate_limit_limit = source["rate_limit_limit"];
	        this.rate_limit_reset = source["rate_limit_reset"];
	        this.agent_id = source["agent_id"];
	        this.session_id = source["session_id"];
	        this.price_evidence = this.convertValues(source["price_evidence"], PriceEvidence);
	        this.project_id = source["project_id"];
	        this.cost_center = source["cost_center"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

