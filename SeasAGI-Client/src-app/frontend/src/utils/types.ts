export interface Channel {
  channel_id: string;
  channel_type: "platform" | "custom";
  provider_type: string;
  display_name: string;
  base_url: string;
  enabled: boolean;
  health_status: "unknown" | "healthy" | "unhealthy";
  source?: "enterprise" | "platform" | "";
  provider_specific_config: Record<string, string>;
  supported_modalities?: string[];
  models?: string[];
  api_key?: string;
  api_keys?: string[];
  retry_config?: RetryConfig;
  last_error?: string;
  extra?: Record<string, string>;
  // P2-6 subscription accounts: client_id and token endpoint are displayable metadata; refresh token / client secret are never echoed.
  auth_type?: "api_key" | "oauth" | "none";
  oauth_client_id?: string;
  oauth_token_url?: string;
  oauth_refresh_token?: string;
  oauth_client_secret?: string;
}

export interface RetryConfig {
  max_retries: number;
  initial_backoff_ms: number;
  max_backoff_ms: number;
  jitter: boolean;
}

export interface ModelMapping {
  logical_model_name: string;
  channel_id: string;
  upstream_model_name: string;
  is_default: boolean;
}

export interface DiscoveredModel {
  channel_id: string;
  model_id: string;
  model_name: string;
  discovered_at: string;
}

export interface RouteStep {
  channel_id: string;
  upstream_model: string;
  status: string;
  error?: string;
  step_role?: string;
  within_step?: boolean;
  latency_ms?: number;
}

export interface RequestLog {
  request_id: string;
  created_at: string;
  logical_model_name: string;
  channel_id: string;
  upstream_model: string;
  route_trace: string;
  route_steps: RouteStep[];
  status: "success" | "failure";
  duration_ms: number;
  http_status: number;
  ttft_ms: number;
  input_tokens: number;
  output_tokens: number;
  error_code: string | null;
  error_message: string | null;
  applied_constraints?: string;
  intent_scenario?: string;
  request_payload?: string;
  // MITM routing observability fields (the full rewrite from source tool → target)
  mitm_target?: string;
  mitm_rule_id?: string;
  requested_model?: string;
  resolved_target?: string;
  prev_hash?: string;
  hash?: string;
}

// LiveTraceStatus mirrors backend livetrace.Status.
export type LiveTraceStatus = "running" | "committed" | "success" | "failure" | "canceled";

// LiveTraceStep is one routing hop of an in-flight request (backend livetrace.Step).
export interface LiveTraceStep {
  round: number; // 0 = hop that never reached an upstream (circuit open, cooldown, hold wait)
  channel_id: string;
  upstream_model: string;
  target_protocol?: string;
  step_role?: string;
  within_step?: boolean;
  status: string; // running / success / retryable_failure / interrupted / failure / circuit_open / hold_wait ...
  error?: string;
  started_at: string;
  latency_ms: number;
}

// LiveTrace is the snapshot pushed through the gateway:trace_update event (backend livetrace.Snapshot).
// It carries routing metadata only, never request/response bodies.
export interface LiveTrace {
  request_id: string;
  seq: number;
  status: LiveTraceStatus;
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
  route_steps: LiveTraceStep[];
  ttft_ms: number;
  duration_ms: number;
  output_chunks: number;
  http_status?: number;
  usage?: { input_tokens: number; output_tokens: number };
  error?: string;
}

export interface CandidateProvider {
  channel_id: string;
  model: string;
  priority: number;
  health_status?: "unknown" | "healthy" | "unhealthy";
}

export interface RequestConstraints {
  max_price?: number;
  max_latency_ms?: number;
  min_throughput?: number;
  data_policy?: "local_only" | "cloud_only" | "any";
  zdr_required?: boolean;
  allow_cross_provider_fallback?: boolean;
  allow_cross_step_fallback?: boolean;
}

export interface ModelComboStep {
  channel_id?: string;
  model: string;
  step_role?: "primary" | "backup" | "last_resort";
  providers?: CandidateProvider[];
  channels?: string[];
  selection_policy?: "stability" | "cost" | "latency" | "throughput" | "free_first";
  allow_provider_fallback?: boolean;
  allow_cross_provider_fallback?: boolean;
}

export interface ComboTier {
  steps: ModelComboStep[];
}

export interface ModelCombo {
  combo_id?: string;
  name: string;
  logical_name?: string;
  display_name?: string;
  description?: string;
  tags?: string[];
  steps: ModelComboStep[];
  tiers?: Record<string, ComboTier>;
  models?: string[];
  strategy: string;
  sticky_uses: number;
  quick_strategy?: QuickStrategy["alias"];
  task_profile?: TaskProfile;
  status?: "draft" | "active" | "archived";
  source?: "local" | "official" | "tenant" | "custom" | "cloud";
  version?: number;
  // P3-21 market priority: true/default = try grant:// market assets first and fall back to own Key when exhausted; false = ignore market assets.
  market_priority?: boolean;
  // Fusion strategy (strategy=fusion): call each step's model concurrently, then let a reviewer model synthesize the final answer.
  fusion_judge_model?: string;
  fusion_max_parallel?: number;
  fusion_synthesis_prompt?: string;
}

// MITM routing action: passthrough=no rewrite; combo=rewrite to a Combo name; model=rewrite to a logical model name
export type MITMAction = "passthrough" | "combo" | "model";

// MITMRoutingRule describes a "source tool → target" routing mapping rule.
// Three-dimensional match (all must hold to hit): exact target_id (empty/`*` = any), endpoint_path prefix, exact request_model or prefix wildcard with a trailing `*`.
export interface MITMRoutingRule {
  id: string;
  enabled: boolean;
  priority: number;
  target_id?: string;
  endpoint_path?: string;
  request_model?: string;
  action: MITMAction;
  combo_name?: string;
  model?: string;
  constraints?: Record<string, any>;
  // Rule source: local (default, editable, pinned to top) | enterprise (delivered by enterprise, read-only, pinned to bottom)
  source?: "local" | "enterprise" | string;
}

// MITM header consistency check mode: lenient (default, audit only) | strict (reject with 4xx)
export type MITMSecurityMode = "lenient" | "strict";

// MITMRoutingConfig is the routing mapping config for MITM-intercepted requests (including the global default action).
export interface MITMRoutingConfig {
  enabled: boolean;
  default_action: MITMAction;
  default_combo_name?: string;
  default_model?: string;
  security_mode?: MITMSecurityMode;
  rules: MITMRoutingRule[];
}

export interface AppConfig {
  listen_port: number;
  default_model: string;
  default_channel_id: string;
  default_combo_name?: string;
  routing_strategy: string;
  sticky_channel_use: number;
  auto_launch: boolean;
  auto_update: boolean;
  log_retention_days: number;
  analytics_enabled: boolean;
  locale: string;
  rtk_enabled: boolean;
  rtk_max_output_chars: number;
  context_compact_enabled?: boolean;
  context_compact_max_tokens?: number;
  context_compact_user_tokens?: number;
  context_compact_tool_tokens?: number;
  caveman_enabled: boolean;
  caveman_style: string;
  plugin_enabled?: Record<string, boolean>;
  budget_guard_block?: boolean;
  webhook_notify_url?: string;
  model_combos: ModelCombo[];
  combo_templates: ModelCombo[];
  platform_api_base_url: string;
}

export interface AuthState {
  is_logged_in: boolean;
  user_id: string | null;
  email: string | null;
  last_login_at: string | null;
}

// SemanticCandidate is one semantic routing candidate (P1-2).
export interface SemanticCandidate {
  id: string;
  model: string;
  description?: string;
}

// SemanticRoutingConfig is the client-side semantic routing config; disabled by default.
export interface SemanticRoutingConfig {
  enabled: boolean;
  alias: string;
  endpoint: string;
  model: string;
  classifier_timeout_ms: number;
  min_confidence: number;
  default_candidate: string;
  candidates: SemanticCandidate[];
  max_input_bytes: number;
}

// ModelPricing is one model price entry (micro-USD per 1M tokens).
export interface ModelPricing {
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
}

// PriceEvidence is the auditable pricing snapshot for one request (P0-2).
export interface PriceEvidence {
  model: string;
  source: "priced" | "fallback" | "skipped" | string;
  version: string;
  currency: string;
  unit: string;
  price: ModelPricing;
  cost_micro: number;
  // Catalog layer the price came from: override (user edit), online (synced
  // models.dev snapshot) or static (built-in table). Absent for fallback.
  layer?: "override" | "online" | "static" | string;
  catalog_version?: string;
  shadow_price?: ModelPricing;
  shadow_cost_micro?: number;
  shadow_delta_micro?: number;
}

// PricingSyncStatus is the runtime model price sync state (models.dev).
export interface PricingSyncStatus {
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
}

// PricingSyncConfig controls automatic price sync; disable it for fully offline use.
export interface PricingSyncConfig {
  enabled: boolean;
  interval_hours: number;
  url?: string;
  timeout_seconds?: number;
}

// UsageRecord is one local accounting record with price evidence.
export interface UsageRecord {
  timestamp: string;
  channel_id: string;
  channel_name: string;
  model: string;
  request_count: number;
  input_tokens: number;
  output_tokens: number;
  cost_micro: number;
  cost_usd: number;
  pricing_status?: string;
  billing_skipped?: boolean;
  cost_estimated?: boolean;
  price_evidence?: PriceEvidence;
  // Token Market reconciliation attribution (P0): grant + relay
  // billing request id for market calls; attestation is the E2E usage
  // attestation the local node produced (seller side only).
  grant_id?: string;
  relay_request_id?: string;
  attestation?: string;
}

// ProjectUsage is usage aggregated per project/cost center (P0-3).
export interface ProjectUsage {
  project_id: string;
  cost_center: string;
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cost_micro: number;
  cost_usd: number;
}

// AttributionConfig is the local default project/cost center; headers override it.
export interface AttributionConfig {
  default_project_id?: string;
  default_cost_center?: string;
}

// BillReconciliationEntry is one discrepancy entry in bill reconciliation (P0-1).
export interface BillReconciliationEntry {
  date: string;
  model: string;
  status: "matched" | "provider_only" | "local_only" | "amount_mismatch" | string;
  bill_input_tokens: number;
  bill_output_tokens: number;
  local_input_tokens: number;
  local_output_tokens: number;
  bill_cost_micro: number;
  local_cost_micro: number;
  diff_micro: number;
  note?: string;
}

export interface BillReconciliationSummary {
  matched: number;
  provider_only: number;
  local_only: number;
  amount_mismatch: number;
}

// BillReconciliationReport is the local bill reconciliation result.
export interface BillReconciliationReport {
  generated_at: string;
  rule: {
    amount_tolerance_micro: number;
    ratio_tolerance: number;
    date_from?: string;
    date_to?: string;
  };
  summary: BillReconciliationSummary;
  entries: BillReconciliationEntry[];
  bill_cost_micro: number;
  local_cost_micro: number;
  diff_micro: number;
  warnings?: string[];
}

// ReconcileRequest is the input passed to the local reconciliation engine.
export interface ReconcileRequest {
  csv: string;
  amount_tolerance_usd: number;
  ratio_tolerance: number;
  date_from?: string;
  date_to?: string;
  mapping?: Record<string, string>;
}

// SecurityConfig corresponds to the client content governance config (ENH-5).
export interface SecurityConfig {
  pii_masking_enabled: boolean;
  prompt_injection_action: "off" | "log" | "block" | string;
  error_sanitize_enabled: boolean;
  guardrail_overrides?: Record<string, string>;
  // Model-level content moderation: off by default; when enabled, calls an OpenAI Chat-compatible classification endpoint.
  model_guardrail_enabled?: boolean;
  model_guardrail_action?: "warn" | "block" | string;
  model_guardrail_endpoint?: string;
  model_guardrail_model?: string;
  model_guardrail_threshold?: number;
  model_guardrail_on_unavailable?: "fail_closed" | "allow_with_audit" | string;
  model_guardrail_timeout_ms?: number;
}

// GuardrailHit is the most recent content governance hit (already sanitized).
export interface GuardrailHit {
  rule: string;
  hook: string;
  stage: string;
  severity: string;
  mode: string;
  count: number;
  sample: string;
  at: number;
}

// ResponseCacheConfig corresponds to the client response cache config (ENH-6).
export interface ResponseCacheConfig {
  enabled: boolean;
  ttl_seconds: number;
  max_entries: number;
}

// ResponseCacheStats corresponds to the client response cache hit statistics (ENH-6).
export interface ResponseCacheStats {
  enabled: boolean;
  hit_count: number;
  miss_count: number;
  hit_rate: number;
  saved_tokens: number;
  saved_cost_micro: number;
  entries: number;
}

export interface OAuthProvider {
  name: string;
  client_id: string;
}

export interface LoginStatus {
  IsLoggedIn: boolean;
  UserID?: string;
  Email?: string;
}

export interface LoginResult {
  accessToken: string;
  refreshToken: string;
}

export interface CloudUsage {
  month_requests: number;
  month_input_tokens: number;
  month_output_tokens: number;
  total_cost_usd: number;
}

export interface CloudBilling {
  plan_id: string;
  plan_name: string;
  price: number;
  quota: number;
  used_quota: number;
  renewal_date: string;
  relay_enabled: boolean;
  relay_gateways?: RelayGateway[];
  overage_cost?: number;
  overage_requests?: number;
}

export interface PolicyConflict {
  field: string;
  local_value: string;
  remote_value: string;
  severity: "info" | "warning" | "error";
}

export interface SyncState {
  status: "idle" | "syncing" | "synced" | "error";
  config_version: number;
  last_sync_at: string | null;
  force_applied: boolean;
  policy_conflicts: PolicyConflict[];
  enterprise_locked: boolean;
}

export interface RelayGateway {
  gateway_id: string;
  name: string;
  region: string;
  host: string;
  port: number;
  supports_federation?: boolean;
}

export interface OverageRecord {
  overage_id: string;
  user_id: string;
  plan_id: string;
  billing_period: string;
  overage_requests: number;
  overage_cost: number;
  currency: string;
  billed: boolean;
  invoice_id: string;
  created_at: string;
}

export interface Invoice {
  invoice_id: string;
  period_start: string;
  period_end: string;
  total_requests: number;
  total_input_tokens: number;
  total_output_tokens: number;
  total_cost: number;
  status: string;
  created_at: string;
}

export type PlanTier = "free" | "pro" | "teams" | "enterprise";

export interface CloudCombo {
  name: string;
  models: string[];
  description: string;
  strategy: string;
}

export interface OptimizationRecommendation {
  type?: string;
  from_model: string;
  to_model: string;
  model_tag: string;
  channel_id: string;
  channel_name: string;
  savings_usd: number;
  quality_diff: string;
  avg_latency_ms: number;
  error_rate: number;
  reason: string;
}

export interface OptimizationPlan {
  recommendations: OptimizationRecommendation[];
  monthly_savings: number;
  strategy: string;
  mode: string;
  task_type?: TaskProfile["task_type"];
}

export interface OptimizationScenario {
  task_type: TaskProfile["task_type"];
  combo_name?: string;
  system_prompt?: string;
}

export interface OptimizationScenariosState {
  active: string;
  scenarios: OptimizationScenario[];
}

export interface OptimizationConfig {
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
}

export interface ModelStatsEntry {
  model: string;
  total_requests: number;
  total_errors: number;
  avg_latency_ms: number;
  error_rate: number;
}

export interface UsageSummary {
  month_requests: number;
  month_input_tokens: number;
  month_output_tokens: number;
  month_cost_usd: number;
}

export interface RuntimeStatus {
  gateway_running: boolean;
  listen_port: number;
  default_model: string | null;
  default_channel_id: string | null;
  default_combo_name?: string | null;
}

export interface ProviderHealthMetric {
  metric_id: string;
  provider_id: string;
  channel_id: string;
  tenant_id: string;
  success_rate: number;
  error_rate: number;
  avg_latency_ms: number;
  total_requests: number;
  total_errors: number;
  window_error_rate: number;
  is_circuit_open: boolean;
  cooldown_until?: string | null;
  last_error_at?: string | null;
  last_success_at?: string | null;
  penalty_score: number;
  recorded_at: string;
}

export interface ProviderHealthSummary {
  provider_id: string;
  total_requests: number;
  total_errors: number;
  avg_success_rate: number;
  avg_error_rate: number;
  avg_latency_ms: number;
  avg_window_error_rate: number;
  avg_penalty_score: number;
  circuit_open_count: number;
}

export interface BYOKPolicy {
  policy_id: string;
  enterprise_id: string;
  tenant_id: string;
  priority_channels: string[];
  allow_fallback: boolean;
  fallback_order: string[];
  cross_boundary_fallback: boolean;
  enterprise_only: boolean;
  max_cost_per_request: number;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface TaskProfile {
  task_type: "general_chat" | "tool_calling" | "structured_output" | "long_context" | "vision";
  priority_providers: string[];
  fallback_order: string[];
  max_cost_per_request?: number;
  max_latency_ms?: number;
  min_success_rate?: number;
}

export type QuickStrategyAlias =
  | "quality_first"
  | "cost_first"
  | "balanced"
  | "stable_first"
  | "speed_first"
  | "tools_first";

export interface QuickStrategy {
  alias: QuickStrategyAlias;
  display_name: string;
  description: string;
  task_profile: TaskProfile;
  combo_constraints?: {
    min_steps?: number;
    max_steps?: number;
    allowed_strategies?: string[];
  };
}

// MITM proxy status
export interface ModelIndexEntry {
  // Server-side ids are opaque strings; keeping them typed as string avoids precision loss.
  id: string;
  category: string;
  rank: number;
  model_name: string;
  provider: string;
  provider_logo: string;
  release_date: string;
  eval_count: number;
  evidence_status: string;
  input_price: number;
  output_price: number;
  consensus_score: number;
  detail_url: string;
  // Operator-authored disclosure; empty means undisclosed (rendered explicitly, never blank).
  data_policy?: string;
  source_key: string;
  updated_at: string;
}

export interface ModelIndexData {
  category: string;
  updated_at: string;
  count?: number;
  entries: ModelIndexEntry[];
}

export interface MITMStatus {
  state: "stopped" | "starting" | "running" | "stopping" | "error";
  proxy_port: number;
  ca_installed: boolean;
  rules_count: number;
  system_proxy: boolean;
  system_proxy_active: boolean;
  residual_system_proxy: boolean;
  last_error?: string;
}
