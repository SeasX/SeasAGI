export namespace auth {
	
	export class AuthInfo {
	    is_logged_in: boolean;
	    user_id?: string;
	    email?: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.is_logged_in = source["is_logged_in"];
	        this.user_id = source["user_id"];
	        this.email = source["email"];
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
	
	export class MarketNodeConfig {
	    node_id?: string;
	    node_url?: string;
	    listen_port?: number;
	    models?: string[];
	    wire_protocols?: string[];
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MarketNodeConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.node_id = source["node_id"];
	        this.node_url = source["node_url"];
	        this.listen_port = source["listen_port"];
	        this.models = source["models"];
	        this.wire_protocols = source["wire_protocols"];
	        this.enabled = source["enabled"];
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
	
	    static createFrom(source: any = {}) {
	        return new SecurityConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pii_masking_enabled = source["pii_masking_enabled"];
	        this.prompt_injection_action = source["prompt_injection_action"];
	        this.error_sanitize_enabled = source["error_sanitize_enabled"];
	        this.guardrail_overrides = source["guardrail_overrides"];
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
	    selected_grant_id?: string;
	    selected_grant_relay_url?: string;
	    grant_fallback_to_byok?: boolean;
	    market_node?: MarketNodeConfig;
	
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
	        this.selected_grant_id = source["selected_grant_id"];
	        this.selected_grant_relay_url = source["selected_grant_relay_url"];
	        this.grant_fallback_to_byok = source["grant_fallback_to_byok"];
	        this.market_node = this.convertValues(source["market_node"], MarketNodeConfig);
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
	    max_concurrent?: number;
	    oauth_refresh_token?: string;
	    oauth_client_id?: string;
	    oauth_client_secret?: string;
	    oauth_token_url?: string;
	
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
	        this.max_concurrent = source["max_concurrent"];
	        this.oauth_refresh_token = source["oauth_refresh_token"];
	        this.oauth_client_id = source["oauth_client_id"];
	        this.oauth_client_secret = source["oauth_client_secret"];
	        this.oauth_token_url = source["oauth_token_url"];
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

}

