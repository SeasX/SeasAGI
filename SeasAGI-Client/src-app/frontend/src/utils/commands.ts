import type { Channel, DiscoveredModel, LiveTrace, RequestLog, RuntimeStatus, AuthState, AppConfig, ModelCombo, CloudUsage, CloudBilling, CloudCombo, OptimizationPlan, OptimizationConfig, OptimizationScenariosState, ModelStatsEntry, UsageSummary, ProviderHealthMetric, ProviderHealthSummary, BYOKPolicy, QuickStrategy, TaskProfile, MITMStatus, MITMRoutingConfig, OverageRecord, Invoice, OAuthProvider, SecurityConfig, GuardrailHit, ResponseCacheConfig, ResponseCacheStats, SemanticRoutingConfig, UsageRecord, ModelPricing, PricingSyncStatus, PricingSyncConfig, ProjectUsage, AttributionConfig, BillReconciliationReport, ReconcileRequest } from "../utils/types";
export type { GrantUsageTotals, GrantUsageRequestRow, GrantUsageRequestsPage, GrantActivityMatch, GrantReconcileModel, GrantReconcileResult, MarketDispute, EvidencePack, EvidencePackDownload, PayoutItemAdjustment, PayoutItemDetail } from "./marketTypes";

export type LocalTokenStatus = { present: boolean; masked: string };

// ChannelSubscriptionStatus is the token status for subscription accounts (P2-6): timestamps and error summary only, never tokens/keys.
export interface ChannelSubscriptionStatus {
  channel_id: string;
  mode: "oauth" | "api_key" | "none";
  cached: boolean;
  expires_at?: string;
  expires_in_sec: number;
  needs_refresh: boolean;
  last_refresh_at?: string;
  last_attempt_at?: string;
  last_error?: string;
}

// CodingToolStatus is the tool status for the "Coding Tools" page. It contains only redacted snippets (Token replaced with placeholders);
// the real Token is written to the clipboard by the backend and never passes through the renderer (CL-S5).
export interface CodingToolStatus {
  tool: "claude-code" | "codex" | "opencode" | "copilot" | "cursor" | "trae" | "cline" | "qoder" | "hermes" | "openclaw" | "workbuddy" | "freebuff";
  strategy: "json" | "toml" | "yaml" | "guided";
  writable: boolean;
  configPath: string;
  exists: boolean;
  connected: boolean;
  drifted: boolean;
  backupPath?: string;
  language: "json" | "toml" | "yaml" | "text";
  configSnippet: string;
  envSnippet?: string;
}

// CodingToolRevertResult is one tool's outcome in a restore-all run.
export interface CodingToolRevertResult {
  tool: string;
  configPath: string;
  reverted: boolean;
  skipped: boolean;
  error?: string;
}

// EntitlementSnapshot is the capability entitlement currently in effect on the client:
// capabilities issued by /license/entitlement are merged with local defaults; verified=true means Ed25519 signature verification passed.
export interface EntitlementSnapshot {
  user_id?: string;
  tenant_id?: string;
  plan_id: string;
  capabilities: string[];
  models?: string[];
  expires_at?: string;
  signed: boolean;
  verified: boolean;
  source: string;
  updated_at?: string;
}

// ActiveGrant is a Token Market subscription grant (R3-4: replaces Record<string, any> so field typos are caught at compile time).
// The index signature is kept for existing call sites that consume it as Record<string, any>.
export interface ActiveGrantModel {
  model_id: string;
  wire_protocol?: string;
  input_price_per_1m?: number;
  output_price_per_1m?: number;
}

export interface ActiveGrant {
  grant_id: string;
  grantor_user_id?: string;
  channel_id?: string;
  token_fingerprint?: string;
  granted_quota_usd?: number;
  used_quota_usd?: number;
  remaining_quota?: number;
  granted_tokens?: number;
  used_tokens?: number;
  remaining_tokens?: number;
  status?: string;
  expires_at?: string;
  models?: ActiveGrantModel[];
  [key: string]: any;
}

type WailsAppApi = {
  ListActiveRequestTraces(): Promise<LiveTrace[]>;
  InterruptActiveRound(requestId: string, round: number): Promise<void>;
  CancelActiveRequest(requestId: string): Promise<void>;
  StartLocalGateway(): Promise<void>;
  StopLocalGateway(): Promise<void>;
  SetGatewayPort(port: number): Promise<void>;
  GetRuntimeStatus(): Promise<RuntimeStatus>;
  Login(email: string, password: string): Promise<void>;
  Logout(): Promise<void>;
  Register(email: string, password: string, displayName: string): Promise<void>;
  GetOAuthProviders(): Promise<OAuthProvider[]>;
  StartOAuthLogin(provider: string): Promise<void>;
  GetCloudUsage(): Promise<CloudUsage>;
  GetCloudBilling(): Promise<CloudBilling>;
  GetOverageUsage(): Promise<OverageRecord | null>;
  PlatformRequest(method: string, path: string, body: string): Promise<{ status: number; body: any }>;
  GetRecommendedCombos(): Promise<CloudCombo[]>;
  GetOptimizationPlan(mode: string, taskType: string): Promise<OptimizationPlan>;
  GetUsageSummary(): Promise<UsageSummary>;
  GetRecentUsageRecords(limit: number): Promise<UsageRecord[]>;
  GetShadowPricing(): Promise<ModelPricing[]>;
  SetShadowPricing(pricing: ModelPricing[]): Promise<void>;
  GetPricingSyncStatus(): Promise<PricingSyncStatus>;
  SyncModelPricesNow(): Promise<PricingSyncStatus>;
  GetPricingSyncConfig(): Promise<PricingSyncConfig>;
  SetPricingSyncConfig(cfg: PricingSyncConfig): Promise<PricingSyncStatus>;
  GetProjectUsage(): Promise<ProjectUsage[]>;
  GetAttribution(): Promise<AttributionConfig>;
  SetAttribution(cfg: AttributionConfig): Promise<void>;
  ReconcileProviderBill(req: ReconcileRequest): Promise<BillReconciliationReport>;
  GetOptimizationConfig(): Promise<OptimizationConfig>;
  SetOptimizationConfig(cfg: Record<string, any>): Promise<void>;
  GetOptimizationScenarios(): Promise<OptimizationScenariosState>;
  SetActiveOptimizationScenario(taskType: string): Promise<OptimizationScenariosState>;
  UpdateOptimizationScenario(taskType: string, comboName: string, systemPrompt: string): Promise<OptimizationScenariosState>;
  ResetOptimizationScenario(taskType: string): Promise<OptimizationScenariosState>;
  ApplyRecommendation(toModel: string, preset: string): Promise<void>;
  PreviewComboOptimization(mode: string, taskType: string): Promise<any>;
  ApplyComboOptimization(toModel: string, preset: string, updateExisting: boolean): Promise<void>;
  GetComboRouteMetrics(): Promise<any[]>;
  SimulateIntentRouting(prompt: string, model: string): Promise<any>;
  GetIntentScenarioStats(): Promise<any[]>;
  GetRoutingInstinct(): Promise<Record<string, any>>;
  GetStandingSummary(): Promise<Record<string, any>>;
  GetFactProjects(): Promise<string[]>;
  GetProjectFacts(project: string): Promise<any[]>;
  RebuildProjectFacts(app: string): Promise<Record<string, any>>;
  GetDefaultComboName(): Promise<string>;
  SetDefaultComboName(name: string): Promise<void>;
  GetComboByName(name: string): Promise<ModelCombo>;
  SyncOptimizationConfigToCloud(): Promise<void>;
  SyncOptimizationConfigFromCloud(): Promise<OptimizationConfig | null>;
  FetchModelStats(): Promise<ModelStatsEntry[]>;
  FetchModelsFromURL(modelsURL: string, apiKey: string): Promise<{ models: string[]; total: number }>;
  GetAuthState(): Promise<AuthState>;
  GetEntitlement(): Promise<EntitlementSnapshot>;
  RefreshEntitlement(): Promise<EntitlementSnapshot>;
  HasCapability(capability: string): Promise<boolean>;
  ListChannels(): Promise<Channel[]>;
  SaveCustomChannel(channel: Channel): Promise<string>;
  DeleteCustomChannel(channelId: string): Promise<void>;
  TestCustomChannel(channelId: string): Promise<Record<string, any>>;
  TestChannelDirect(channelId: string): Promise<Record<string, any>>;
  GetChannelSubscriptionStatus(channelId: string): Promise<ChannelSubscriptionStatus>;
  RefreshChannelSubscriptionToken(channelId: string): Promise<ChannelSubscriptionStatus>;
  StartClaudeSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus>;
  StartCodexSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus>;
  StartGrokSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus>;
  GetSubscriptionUsage(channelId: string): Promise<SubscriptionUsage>;
  StartGeminiSubscriptionLogin(channelId: string, mode: string): Promise<ChannelSubscriptionStatus>;
  StartAntigravitySubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus>;
  DiscoverModels(channelId: string): Promise<DiscoveredModel[]>;
  ListLogs(limit: number, offset: number): Promise<RequestLog[]>;
  ListLogsFiltered(limit: number, offset: number, status: string, channelId: string, timeFrom: string, timeTo: string, keyword: string): Promise<RequestLog[]>;
  UpdateDefaultModel(modelName: string, channelId: string): Promise<void>;
  GetLocalAccessTokenStatus(): Promise<LocalTokenStatus>;
  CopyLocalAccessToken(): Promise<void>;
  CopyGatewaySnippet(): Promise<void>;
  GetCodingToolSetups(): Promise<CodingToolStatus[]>;
  ApplyCodingToolSetup(tool: string): Promise<CodingToolStatus>;
  RevertCodingToolSetup(tool: string): Promise<void>;
  RevertAllCodingToolSetups(): Promise<CodingToolRevertResult[]>;
  CopyCodingToolSnippet(tool: string): Promise<void>;
  OpenLogsDirectory(): Promise<void>;
  ResetLocalAccessToken(): Promise<LocalTokenStatus>;
  SetAutoLaunch(enabled: boolean): Promise<void>;
  UpdateRoutingSettings(strategy: string, stickyUses: number): Promise<void>;
  ListModelCombos(): Promise<ModelCombo[]>;
  SaveModelCombo(combo: ModelCombo): Promise<void>;
  DeleteModelCombo(name: string): Promise<void>;
  ApplyComboSortPreset(comboName: string, preset: string): Promise<void>;
  ListComboTemplates(): Promise<ModelCombo[]>;
  SaveComboTemplate(template: ModelCombo): Promise<void>;
  DeleteComboTemplate(name: string): Promise<void>;
  RenameComboTemplate(oldName: string, newName: string): Promise<void>;
  GetAppConfig(): Promise<AppConfig>;
  SetRTKSettings(rtkEnabled: boolean, rtkMaxOutputChars: number, cavemanEnabled: boolean, cavemanStyle: string): Promise<void>;
  SetContextCompactSettings(enabled: boolean, maxTokens: number, userTokens: number, toolTokens: number): Promise<void>;
  GetContextCompactStats(): Promise<Record<string, any>>;
  GetRouterBenchTasks(): Promise<RouterBenchTask[]>;
  GetRouterBenchRuns(): Promise<RouterBenchRun[]>;
  RunRouterBench(models: string[], taskIDs: string[], concurrency: number): Promise<Record<string, any>>;
  QuitApp(): Promise<void>;
  SetLocale(locale: string): Promise<void>;
  GetLocale(): Promise<string>;
  GetPlans(): Promise<Record<string, any>[]>;
  FetchActiveGrants(): Promise<ActiveGrant[]>;
  SetSelectedGrant(grantID: string, relayURL: string): Promise<void>;
  GetSelectedGrant(): Promise<Record<string, any>>;
  GetGrantUsageRequests(grantId: string, providerView: boolean, window: string, limit: number, offset: number, model: string, errorClass: string): Promise<Record<string, any>>;
  GetGrantActivity(grantId: string, providerView: boolean): Promise<Record<string, any>>;
  ReconcileGrant(grantId: string, providerView: boolean, windowStart: string, windowEnd: string): Promise<Record<string, any>>;
  CreateGrantDispute(grantId: string, claimedAmountUSD: number, periodStart: string, periodEnd: string, requestIDs: string[], reason: string, detail: string): Promise<Record<string, any>>;
  ListGrantDisputes(grantId: string, providerView: boolean): Promise<Record<string, any>>;
  GetGrantDispute(grantId: string, providerView: boolean, disputeId: string): Promise<Record<string, any>>;
  RespondGrantDispute(grantId: string, disputeId: string, response: string): Promise<Record<string, any>>;
  ListEvidencePacks(grantId: string, providerView: boolean): Promise<Record<string, any>>;
  DownloadEvidencePack(grantId: string, providerView: boolean, packId: string, format: string): Promise<Record<string, any>>;
  GetPayoutItemDetail(itemId: string): Promise<Record<string, any>>;
  ClearSelectedGrant(): Promise<void>;
  GetGrantFallbackToBYOK(): Promise<boolean>;
  SetGrantFallbackToBYOK(enabled: boolean): Promise<void>;
  ChatCompletion(messages: Record<string, any>[], model: string): Promise<Record<string, any>>;
  ChatCompletionForChannel(channelId: string, messages: Record<string, any>[], model: string): Promise<Record<string, any>>;
  ChatCompletionStream(messages: Record<string, any>[], model: string, channelId: string, options: PlaygroundRequestOptions): Promise<string>;
  CancelChatCompletion(requestId: string): Promise<void>;
  ImageGeneration(prompt: string, model: string, params: Record<string, any>): Promise<Record<string, any>>;
  ImageGenerationForChannel(channelId: string, prompt: string, model: string, params: Record<string, any>): Promise<Record<string, any>>;
  VideoGeneration(prompt: string, model: string, params: Record<string, any>): Promise<Record<string, any>>;
  VideoGenerationForChannel(channelId: string, prompt: string, model: string, params: Record<string, any>): Promise<Record<string, any>>;
  SyncCustomChannelsToCloud(channels: Record<string, any>[]): Promise<{ message: string; count: number }>;
  ExportLocalAssets(): Promise<Record<string, any>[]>;
  SyncAssetsToCloud(assets: Record<string, any>[]): Promise<Record<string, any>>;
  ListMyAssets(): Promise<Record<string, any>[]>;
  GetOfficialComboTemplates(): Promise<ModelCombo[]>;
  FetchCloudCombos(): Promise<Record<string, any>[]>;
  PushCloudCombo(logicalName: string, displayName: string, description: string, strategy: string, stickyUses: number, quickStrategy: string, taskProfile: Record<string, any>, stepsJSON: string): Promise<Record<string, any>>;
  UpdateCloudCombo(comboID: string, displayName: string, description: string, strategy: string, stickyUses: number, status: string, quickStrategy: string, taskProfile: Record<string, any>, stepsJSON: string): Promise<void>;
  DeleteCloudCombo(comboID: string): Promise<void>;
  ClearLogs(): Promise<void>;
  DeleteSession(app: string, sessionID: string): Promise<void>;
  SyncPlatformChannels(): Promise<void>;
  SetPlatformChannelEnabled(channelID: string, enabled: boolean): Promise<void>;
  SyncLocalDataToCloud(): Promise<void>;
  OpenInBrowser(url: string): Promise<void>;
  CreateCheckoutSession(planId: string, quantity?: number): Promise<Record<string, any>>;
  GetPlatformAPIBaseURL(): Promise<string>;
  SetPlatformAPIBaseURL(url: string): Promise<void>;
  GetProviderHealthMetrics(providerId?: string): Promise<ProviderHealthMetric[]>;
  GetProviderHealthSummary(): Promise<ProviderHealthSummary[]>;
  GetByokPolicies(): Promise<BYOKPolicy[]>;
  SetByokPolicy(policy: Record<string, any>): Promise<BYOKPolicy>;
  GetQuickStrategies(): Promise<QuickStrategy[]>;
  GetTaskProfiles(): Promise<TaskProfile[]>;
  StartMITM(): Promise<void>;
  StopMITM(): Promise<void>;
  IsMITMRunning(): Promise<boolean>;
  GetMITMStatus(): Promise<MITMStatus>;
  GetMITMRules(): Promise<string[]>;
  AddMITMRule(domain: string): Promise<void>;
  RemoveMITMRule(domain: string): Promise<void>;
  GetMITMRecentIntercepts(n: number): Promise<Record<string, any>[]>;
  GetMITMEnvHint(): Promise<Record<string, string>>;
  TestMITMDomain(domain: string): Promise<Record<string, any>>;
  RunDiagnostics(): Promise<Record<string, any>>;
  RunDoctor(): Promise<Record<string, any>>;
  SetTLSFingerprintProfile(profile: string): Promise<void>;
  ListEvalSuites(): Promise<Record<string, any>[]>;
  CreateEvalSuite(suite: Record<string, any>): Promise<Record<string, any>>;
  RunEvalSuite(suiteID: string): Promise<Record<string, any>>;
  GetEvalScorecard(suiteID: string): Promise<Record<string, any>>;
  ListPlugins(): Promise<Record<string, any>[]>;
  TogglePlugin(pluginName: string, enabled: boolean): Promise<boolean>;
  SetBudgetGuardBlock(block: boolean): Promise<void>;
  SetWebhookNotifyURL(url: string): Promise<void>;
  GetPluginHooks(): Promise<Record<string, any>[]>;
  GetPluginAuditLog(): Promise<Record<string, any>[]>;
  GetMITMTargets(): Promise<Record<string, any>[]>;
  GetMITMRoutingConfig(): Promise<Record<string, any>>;
  SetMITMRoutingConfig(cfg: Record<string, any>): Promise<void>;
  GetMITMEnterpriseRules(): Promise<Record<string, any>[]>;
  FetchMITMRoutingFromEnterprise(): Promise<Record<string, any>>;
  SearchNotion(apiKey: string, query: string): Promise<Record<string, any>>;
  SearchObsidian(apiKey: string, baseURL: string, query: string): Promise<Record<string, any>[]>;
  GetPerfAuditReport(): Promise<Record<string, any>>;
  GetMCPGatewayTools(): Promise<Record<string, any>[]>;
  GetMCPAuditLog(): Promise<Record<string, any>[]>;
  GetLogRotationConfig(): Promise<Record<string, any>>;
  SetLogRotationConfig(config: Record<string, any>): Promise<void>;
  GetCloudSyncStatus(): Promise<Record<string, any>>;
  FetchFreeChannels(region: string): Promise<FreeChannelsResponse>;
  FetchEnterpriseChannels(): Promise<Record<string, any>[]>;
  FetchModelCatalog(): Promise<Record<string, any>[]>;
  FetchModelIndex(category: string): Promise<Record<string, any>>;
  TrackFunnelEvent(event: string, channelID: number, source: string): Promise<Record<string, any>>;
  TrackSponsorEvent(providerID: string, kind: string): Promise<Record<string, any>>;
  GetFreeChannelRewards(): Promise<Record<string, any>>;
  RedeemInviteCode(code: string): Promise<Record<string, any>>;
  FetchMITMTargetsFromEnterprise(): Promise<Record<string, any>>;
  GetRateLimitConfig(): Promise<Record<string, any>>;
  SetRateLimitConfig(config: Record<string, any>): Promise<void>;
  RegisterMarketNode(nodeURL: string, models: string[], protocols: string[]): Promise<Record<string, any>>;
  RegisterTunnelMarketNode(models: string[], protocols: string[]): Promise<Record<string, any>>;
  SetMarketNodeE2ERequired(required: boolean): Promise<Record<string, any>>;
  SetClientTimezone(tz: string): Promise<void>;
  GetClientMessages(): Promise<ClientMessageItem[]>;
  GetUnreadClientMessageCount(): Promise<number>;
  AckClientMessage(id: string, action: string): Promise<void>;
  GetMarketNodeStatus(): Promise<Record<string, any>>;
  DisableMarketNode(): Promise<void>;
  GetSecurityConfig(): Promise<SecurityConfig>;
  SetSecurityConfig(cfg: SecurityConfig): Promise<void>;
  GetSemanticRouting(): Promise<SemanticRoutingConfig>;
  SetSemanticRouting(cfg: SemanticRoutingConfig): Promise<void>;
  GetGuardrailHits(limit: number): Promise<GuardrailHit[]>;
  GetResponseCacheConfig(): Promise<ResponseCacheConfig>;
  SetResponseCacheConfig(cfg: ResponseCacheConfig): Promise<void>;
  GetResponseCacheStats(): Promise<ResponseCacheStats>;
  ResetResponseCache(): Promise<void>;
};

export function getAppApi(): WailsAppApi {
  const win = window as unknown as {
    go?: {
      main?: { App?: WailsAppApi };
      seasagi?: { App?: WailsAppApi };
    };
  };
  const api = win.go?.main?.App ?? win.go?.seasagi?.App;
  if (!api) {
    throw new Error("Wails App bindings are not available");
  }
  return api;
}

export async function startLocalGateway(): Promise<void> {
  return getAppApi().StartLocalGateway();
}

export async function stopLocalGateway(): Promise<void> {
  return getAppApi().StopLocalGateway();
}

export async function setGatewayPort(port: number): Promise<void> {
  return getAppApi().SetGatewayPort(port);
}

export async function getRuntimeStatus(): Promise<RuntimeStatus> {
  return getAppApi().GetRuntimeStatus();
}

export async function login(email: string, password: string): Promise<void> {
  return getAppApi().Login(email, password);
}

export async function logout(): Promise<void> {
  return getAppApi().Logout();
}

export async function getAuthState(): Promise<AuthState> {
  return getAppApi().GetAuthState();
}

export async function getEntitlement(): Promise<EntitlementSnapshot> {
  return getAppApi().GetEntitlement();
}

export async function refreshEntitlement(): Promise<EntitlementSnapshot> {
  return getAppApi().RefreshEntitlement();
}

export async function hasCapability(capability: string): Promise<boolean> {
  return getAppApi().HasCapability(capability);
}

export async function listChannels(): Promise<Channel[]> {
  return getAppApi().ListChannels();
}

export async function saveCustomChannel(channel: Channel): Promise<string> {
  return getAppApi().SaveCustomChannel(channel);
}

export async function deleteCustomChannel(channelId: string): Promise<void> {
  return getAppApi().DeleteCustomChannel(channelId);
}

export async function testCustomChannel(channelId: string): Promise<Record<string, any>> {
  return getAppApi().TestCustomChannel(channelId);
}

export async function testChannelDirect(channelId: string): Promise<Record<string, any>> {
  return getAppApi().TestChannelDirect(channelId);
}

// P2-6: subscription (OAuth) token status and manual refresh.
export async function getChannelSubscriptionStatus(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().GetChannelSubscriptionStatus(channelId);
}

export async function refreshChannelSubscriptionToken(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().RefreshChannelSubscriptionToken(channelId);
}

// Claude subscription OAuth login (browser authorization-code + PKCE flow);
// resolves with the subscription status once credentials are saved.
export async function startClaudeSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().StartClaudeSubscriptionLogin(channelId);
}

// Codex subscription OAuth login (browser authorization-code + PKCE flow);
// resolves with the subscription status once credentials are saved.
export async function startCodexSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().StartCodexSubscriptionLogin(channelId);
}

// Gemini subscription OAuth login (browser authorization-code + PKCE flow);
// resolves with the subscription status once credentials are saved.
export async function startGeminiSubscriptionLogin(channelId: string, mode: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().StartGeminiSubscriptionLogin(channelId, mode);
}

// Antigravity subscription OAuth login (browser authorization-code + PKCE
// flow); resolves with the subscription status once credentials are saved.
export async function startAntigravitySubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().StartAntigravitySubscriptionLogin(channelId);
}

// Grok subscription OAuth login (browser authorization-code + PKCE
// flow); resolves with the subscription status once credentials are saved.
export async function startGrokSubscriptionLogin(channelId: string): Promise<ChannelSubscriptionStatus> {
  return getAppApi().StartGrokSubscriptionLogin(channelId);
}

// SubscriptionUsage is a subscription plan-window snapshot
// (percentages and reset times only, never tokens).
export interface SubscriptionUsageWindow {
  utilization: number;
  resets_at?: string;
}

export interface SubscriptionUsage {
  five_hour?: SubscriptionUsageWindow;
  seven_day?: SubscriptionUsageWindow;
  seven_day_sonnet?: SubscriptionUsageWindow;
  seven_day_fable?: SubscriptionUsageWindow;
  fetched_at: string;
}

// Probe the channel's subscription plan windows (Claude channels
// only today); rejects with an explanatory error for other vendors.
export async function getSubscriptionUsage(channelId: string): Promise<SubscriptionUsage> {
  return getAppApi().GetSubscriptionUsage(channelId);
}

export async function syncPlatformChannels(): Promise<void> {
  return getAppApi().SyncPlatformChannels();
}

export async function setPlatformChannelEnabled(channelID: string, enabled: boolean): Promise<void> {
  return getAppApi().SetPlatformChannelEnabled(channelID, enabled);
}

export async function syncCustomChannelsToCloud(channels: Record<string, any>[]): Promise<{ message: string; count: number }> {
  return getAppApi().SyncCustomChannelsToCloud(channels);
}

// exportLocalAssets generates listable assets from local channels (including credentials and fingerprints).
export async function exportLocalAssets(): Promise<Record<string, any>[]> {
  return getAppApi().ExportLocalAssets();
}

// syncAssetsToCloud registers assets with the enterprise side (encrypted at rest with the enterprise KMS).
export async function syncAssetsToCloud(assets: Record<string, any>[]): Promise<Record<string, any>> {
  return getAppApi().SyncAssetsToCloud(assets);
}

// listMyAssets fetches the enterprise asset registry (without credentials).
export async function listMyAssets(): Promise<Record<string, any>[]> {
  return getAppApi().ListMyAssets();
}

export async function getPlans(): Promise<Record<string, any>[]> {
  return getAppApi().GetPlans();
}

export async function chatCompletion(messages: Record<string, any>[], model: string): Promise<Record<string, any>> {
  return getAppApi().ChatCompletion(messages, model);
}

export async function chatCompletionForChannel(channelId: string, messages: Record<string, any>[], model: string): Promise<Record<string, any>> {
  return getAppApi().ChatCompletionForChannel(channelId, messages, model);
}

// Optional parameters for Playground streaming requests; zero values use upstream defaults.
export interface PlaygroundRequestOptions {
  system_prompt?: string;
  temperature?: number;
  max_tokens?: number;
}

// Start a streaming chat and return request_id; incremental content is pushed via the playground:stream event.
export async function chatCompletionStream(
  messages: Record<string, any>[],
  model: string,
  channelId: string,
  options: PlaygroundRequestOptions = {},
): Promise<string> {
  return getAppApi().ChatCompletionStream(messages, model, channelId, options);
}

// Stop the in-flight streaming request.
export async function cancelChatCompletion(requestId: string): Promise<void> {
  return getAppApi().CancelChatCompletion(requestId);
}

export async function imageGeneration(prompt: string, model: string, params: Record<string, any> = {}): Promise<Record<string, any>> {
  return getAppApi().ImageGeneration(prompt, model, params);
}

export async function imageGenerationForChannel(channelId: string, prompt: string, model: string, params: Record<string, any> = {}): Promise<Record<string, any>> {
  return getAppApi().ImageGenerationForChannel(channelId, prompt, model, params);
}

export async function videoGeneration(prompt: string, model: string, params: Record<string, any> = {}): Promise<Record<string, any>> {
  return getAppApi().VideoGeneration(prompt, model, params);
}

export async function videoGenerationForChannel(channelId: string, prompt: string, model: string, params: Record<string, any> = {}): Promise<Record<string, any>> {
  return getAppApi().VideoGenerationForChannel(channelId, prompt, model, params);
}

export async function getUsageSummary(): Promise<UsageSummary> {
  return getAppApi().GetUsageSummary();
}

export async function getRecentUsageRecords(limit: number): Promise<UsageRecord[]> {
  return getAppApi().GetRecentUsageRecords(limit);
}

export async function getShadowPricing(): Promise<ModelPricing[]> {
  return getAppApi().GetShadowPricing();
}

export async function setShadowPricing(pricing: ModelPricing[]): Promise<void> {
  return getAppApi().SetShadowPricing(pricing);
}

export async function getPricingSyncStatus(): Promise<PricingSyncStatus> {
  return getAppApi().GetPricingSyncStatus();
}

// syncModelPricesNow fetches the latest model prices immediately (works even when auto sync is off).
export async function syncModelPricesNow(): Promise<PricingSyncStatus> {
  return getAppApi().SyncModelPricesNow();
}

export async function getPricingSyncConfig(): Promise<PricingSyncConfig> {
  return getAppApi().GetPricingSyncConfig();
}

export async function setPricingSyncConfig(cfg: PricingSyncConfig): Promise<PricingSyncStatus> {
  return getAppApi().SetPricingSyncConfig(cfg);
}

export async function getProjectUsage(): Promise<ProjectUsage[]> {
  return getAppApi().GetProjectUsage();
}

export async function getAttribution(): Promise<AttributionConfig> {
  return getAppApi().GetAttribution();
}

export async function setAttribution(cfg: AttributionConfig): Promise<void> {
  return getAppApi().SetAttribution(cfg);
}

export async function reconcileProviderBill(req: ReconcileRequest): Promise<BillReconciliationReport> {
  return getAppApi().ReconcileProviderBill(req);
}

export async function syncLocalDataToCloud(): Promise<void> {
  return getAppApi().SyncLocalDataToCloud();
}

export async function openInBrowser(url: string): Promise<void> {
  return getAppApi().OpenInBrowser(url);
}

export async function createCheckoutSession(planId: string, quantity?: number): Promise<Record<string, any>> {
  if (quantity && quantity > 1) {
    return getAppApi().CreateCheckoutSession(planId, quantity);
  }
  return getAppApi().CreateCheckoutSession(planId);
}

export interface PlatformResponse {
  status: number;
  // body is typed as unknown: on errors the backend may return a string or an HTML error page,
  // and annotating it as any would let call sites mistake the error body for an object/list. Callers must use the type guards below to parse it.
  body: unknown;
}

// Whether the value is a plain object (not an array, string, or null).
export function isPlatformRecord(value: unknown): value is Record<string, any> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// Normalizes a platform response body into an object; string/HTML error bodies return an empty object to avoid rendering them as a list.
export function asPlatformRecord(body: unknown): Record<string, any> {
  return isPlatformRecord(body) ? body : {};
}

// Reads body.data; string/HTML error bodies never match.
export function getPlatformData<T = any>(body: unknown): T | undefined {
  const record = asPlatformRecord(body);
  return record.data as T | undefined;
}

// Reads body.data and guarantees an array; returns an empty array when it is not an array (callers should confirm the request succeeded first).
export function getPlatformArray<T = any>(body: unknown): T[] {
  const data = getPlatformData<T[]>(body);
  return Array.isArray(data) ? data : [];
}

// Extracts a readable error message from the response body: prefers JSON error/message, otherwise strips HTML tags from the text.
export function describePlatformError(resp: PlatformResponse): string {
  const body = resp.body;
  if (typeof body === "string") {
    const text = body.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();
    return text ? `HTTP ${resp.status}: ${text.slice(0, 300)}` : `HTTP ${resp.status}`;
  }
  if (isPlatformRecord(body)) {
    const candidate = body.error ?? body.message;
    if (typeof candidate === "string" && candidate.trim()) return candidate;
  }
  return `HTTP ${resp.status}`;
}

// platformRequest proxies all platform API calls through the Go backend: the frontend no longer holds or sends platform tokens.
// method: HTTP method; path: platform-relative path (must start with /); body: optional request body (automatically JSON-serialized).
export async function platformRequest(method: string, path: string, body?: unknown): Promise<PlatformResponse> {
  const payload = body === undefined || body === null ? "" : JSON.stringify(body);
  return getAppApi().PlatformRequest(method, path, payload);
}

export async function getPlatformAPIBaseURL(): Promise<string> {
  return getAppApi().GetPlatformAPIBaseURL();
}

export async function setPlatformAPIBaseURL(url: string): Promise<void> {
  return getAppApi().SetPlatformAPIBaseURL(url);
}

export async function discoverModels(channelId: string): Promise<DiscoveredModel[]> {
  return getAppApi().DiscoverModels(channelId);
}

export async function listLogs(limit: number, offset: number): Promise<RequestLog[]> {
  return getAppApi().ListLogs(limit, offset);
}

export async function listLogsFiltered(
  limit: number, offset: number,
  status: string, channelId: string,
  timeFrom: string, timeTo: string,
  keyword: string
): Promise<RequestLog[]> {
  return getAppApi().ListLogsFiltered(limit, offset, status, channelId, timeFrom, timeTo, keyword);
}

// Live request traces: initial snapshot of in-flight (and recently finished) requests; later
// changes arrive through the gateway:trace_update event.
export async function listActiveRequestTraces(): Promise<LiveTrace[]> {
  return (await getAppApi().ListActiveRequestTraces()) || [];
}

// Abort the given upstream round of an in-flight request so the gateway fails over to the next channel.
export async function interruptActiveRound(requestId: string, round: number): Promise<void> {
  return getAppApi().InterruptActiveRound(requestId, round);
}

// Cancel an in-flight request entirely.
export async function cancelActiveRequest(requestId: string): Promise<void> {
  return getAppApi().CancelActiveRequest(requestId);
}

export async function updateDefaultModel(modelName: string, channelId: string): Promise<void> {
  return getAppApi().UpdateDefaultModel(modelName, channelId);
}

export async function getLocalAccessTokenStatus(): Promise<LocalTokenStatus> {
  return getAppApi().GetLocalAccessTokenStatus();
}

export async function copyLocalAccessToken(): Promise<void> {
  return getAppApi().CopyLocalAccessToken();
}

export async function copyGatewaySnippet(): Promise<void> {
  return getAppApi().CopyGatewaySnippet();
}

export async function getCodingToolSetups(): Promise<CodingToolStatus[]> {
  return getAppApi().GetCodingToolSetups();
}

export async function applyCodingToolSetup(tool: string): Promise<CodingToolStatus> {
  return getAppApi().ApplyCodingToolSetup(tool);
}

export async function revertCodingToolSetup(tool: string): Promise<void> {
  return getAppApi().RevertCodingToolSetup(tool);
}

export async function revertAllCodingToolSetups(): Promise<CodingToolRevertResult[]> {
  return getAppApi().RevertAllCodingToolSetups();
}

export async function copyCodingToolSnippet(tool: string): Promise<void> {
  return getAppApi().CopyCodingToolSnippet(tool);
}

export async function openLogsDirectory(): Promise<void> {
  return getAppApi().OpenLogsDirectory();
}

export async function resetLocalAccessToken(): Promise<LocalTokenStatus> {
  return getAppApi().ResetLocalAccessToken();
}

export async function setAutoLaunch(enabled: boolean): Promise<void> {
  return getAppApi().SetAutoLaunch(enabled);
}

export async function updateRoutingSettings(strategy: string, stickyUses: number): Promise<void> {
  return getAppApi().UpdateRoutingSettings(strategy, stickyUses);
}

export async function listModelCombos(): Promise<ModelCombo[]> {
  return getAppApi().ListModelCombos();
}

export async function saveModelCombo(combo: ModelCombo): Promise<void> {
  return getAppApi().SaveModelCombo(combo);
}

export async function deleteModelCombo(name: string): Promise<void> {
  return getAppApi().DeleteModelCombo(name);
}

export async function applyComboSortPreset(comboName: string, preset: string): Promise<void> {
  return getAppApi().ApplyComboSortPreset(comboName, preset);
}

export async function listComboTemplates(): Promise<ModelCombo[]> {
  return getAppApi().ListComboTemplates();
}

export async function saveComboTemplate(template: ModelCombo): Promise<void> {
  return getAppApi().SaveComboTemplate(template);
}

export async function deleteComboTemplate(name: string): Promise<void> {
  return getAppApi().DeleteComboTemplate(name);
}

export async function renameComboTemplate(oldName: string, newName: string): Promise<void> {
  return getAppApi().RenameComboTemplate(oldName, newName);
}

export async function getAppConfig(): Promise<AppConfig> {
  return getAppApi().GetAppConfig();
}

export async function setRTKSettings(
  rtkEnabled: boolean,
  rtkMaxOutputChars: number,
  cavemanEnabled: boolean,
  cavemanStyle: string
): Promise<void> {
  return getAppApi().SetRTKSettings(rtkEnabled, rtkMaxOutputChars, cavemanEnabled, cavemanStyle);
}

export async function setContextCompactSettings(
  enabled: boolean,
  maxTokens: number,
  userTokens: number,
  toolTokens: number
): Promise<void> {
  return getAppApi().SetContextCompactSettings(enabled, maxTokens, userTokens, toolTokens);
}

export async function getContextCompactStats(): Promise<Record<string, any>> {
  return getAppApi().GetContextCompactStats();
}

export interface RouterBenchTask {
  id: string;
  title: string;
  task_type: string;
  expect_contains: string[];
}

export interface RouterBenchRun {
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
}

export async function getRouterBenchTasks(): Promise<RouterBenchTask[]> {
  return getAppApi().GetRouterBenchTasks();
}

export async function getRouterBenchRuns(): Promise<RouterBenchRun[]> {
  return getAppApi().GetRouterBenchRuns();
}

export async function runRouterBench(
  models: string[],
  taskIDs: string[],
  concurrency: number
): Promise<Record<string, any>> {
  return getAppApi().RunRouterBench(models, taskIDs, concurrency);
}

export async function quitApp(): Promise<void> {
  return getAppApi().QuitApp();
}

export async function setLocale(locale: string): Promise<void> {
  return getAppApi().SetLocale(locale);
}

export async function getLocale(): Promise<string> {
  return getAppApi().GetLocale();
}

export async function getOfficialComboTemplates(): Promise<ModelCombo[]> {
  return getAppApi().GetOfficialComboTemplates();
}

export async function fetchCloudCombos(): Promise<Record<string, any>[]> {
  return getAppApi().FetchCloudCombos();
}

export async function pushCloudCombo(
  logicalName: string,
  displayName: string,
  description: string,
  strategy: string,
  stickyUses: number,
  quickStrategy: string,
  taskProfile: Record<string, any>,
  stepsJSON: string
): Promise<Record<string, any>> {
  return getAppApi().PushCloudCombo(logicalName, displayName, description, strategy, stickyUses, quickStrategy, taskProfile, stepsJSON);
}

export async function updateCloudCombo(
  comboID: string,
  displayName: string,
  description: string,
  strategy: string,
  stickyUses: number,
  status: string,
  quickStrategy: string,
  taskProfile: Record<string, any>,
  stepsJSON: string
): Promise<void> {
  return getAppApi().UpdateCloudCombo(comboID, displayName, description, strategy, stickyUses, status, quickStrategy, taskProfile, stepsJSON);
}

export async function deleteCloudCombo(comboID: string): Promise<void> {
  return getAppApi().DeleteCloudCombo(comboID);
}

export async function clearLogs(): Promise<void> {
  return getAppApi().ClearLogs();
}

export async function deleteSession(app: string, sessionID: string): Promise<void> {
  return getAppApi().DeleteSession(app, sessionID);
}

export async function register(email: string, password: string, displayName: string): Promise<void> {
  return getAppApi().Register(email, password, displayName);
}

export async function getOAuthProviders(): Promise<OAuthProvider[]> {
  return getAppApi().GetOAuthProviders();
}

export async function startOAuthLogin(provider: string): Promise<void> {
  return getAppApi().StartOAuthLogin(provider);
}

export async function getCloudUsage(): Promise<CloudUsage> {
  return getAppApi().GetCloudUsage();
}

export async function getCloudBilling(): Promise<CloudBilling> {
  return getAppApi().GetCloudBilling();
}

export async function getOverageUsage(): Promise<OverageRecord | null> {
  return getAppApi().GetOverageUsage();
}

// getInvoices proxies the platform invoice list endpoint through the Go backend and returns the current user's invoices.
export async function getInvoices(): Promise<Invoice[]> {
  const res = await platformRequest("GET", "/invoices");
  if (res.status !== 200) throw new Error(describePlatformError(res));
  if (Array.isArray(res.body)) return res.body as Invoice[];
  const data = getPlatformData<Invoice[]>(res.body);
  if (Array.isArray(data)) return data;
  // A string/HTML error body must not be treated as "no invoices"
  if (typeof res.body === "string" && res.body.trim()) {
    throw new Error(describePlatformError(res));
  }
  return [];
}

export async function fetchActiveGrants(): Promise<ActiveGrant[]> {
  return getAppApi().FetchActiveGrants();
}

export { getGrantUsageRequests, getGrantActivity, reconcileGrant, createGrantDispute, listGrantDisputes, getGrantDispute, respondGrantDispute, listEvidencePacks, downloadEvidencePack, getPayoutItemDetail } from "./commands_market";
export async function setSelectedGrant(grantID: string, relayURL: string): Promise<void> {
  return getAppApi().SetSelectedGrant(grantID, relayURL);
}

export async function getSelectedGrant(): Promise<Record<string, any>> {
  return getAppApi().GetSelectedGrant();
}

export async function clearSelectedGrant(): Promise<void> {
  return getAppApi().ClearSelectedGrant();
}

export async function getGrantFallbackToBYOK(): Promise<boolean> {
  return getAppApi().GetGrantFallbackToBYOK();
}

export async function setGrantFallbackToBYOK(enabled: boolean): Promise<void> {
  return getAppApi().SetGrantFallbackToBYOK(enabled);
}

export async function getRecommendedCombos(): Promise<CloudCombo[]> {
  return getAppApi().GetRecommendedCombos();
}

export async function getOptimizationPlan(mode?: string, taskType?: string): Promise<OptimizationPlan> {
  return getAppApi().GetOptimizationPlan(mode || "value_first", taskType || "general_chat");
}

export async function getQuickStrategies(): Promise<QuickStrategy[]> {
  return getAppApi().GetQuickStrategies();
}

export async function getTaskProfiles(): Promise<TaskProfile[]> {
  return getAppApi().GetTaskProfiles();
}

export async function getOptimizationConfig(): Promise<OptimizationConfig> {
  return getAppApi().GetOptimizationConfig();
}

export async function setOptimizationConfig(cfg: Record<string, any>): Promise<void> {
  return getAppApi().SetOptimizationConfig(cfg);
}

export async function getOptimizationScenarios(): Promise<OptimizationScenariosState> {
  return getAppApi().GetOptimizationScenarios();
}

export async function setActiveOptimizationScenario(taskType: string): Promise<OptimizationScenariosState> {
  return getAppApi().SetActiveOptimizationScenario(taskType);
}

export async function updateOptimizationScenario(
  taskType: string,
  comboName: string,
  systemPrompt: string,
): Promise<OptimizationScenariosState> {
  return getAppApi().UpdateOptimizationScenario(taskType, comboName, systemPrompt);
}

export async function resetOptimizationScenario(taskType: string): Promise<OptimizationScenariosState> {
  return getAppApi().ResetOptimizationScenario(taskType);
}

export async function applyRecommendation(toModel: string, preset: string): Promise<void> {
  return getAppApi().ApplyRecommendation(toModel, preset);
}

export async function previewComboOptimization(mode: string, taskType: string): Promise<any> {
  return getAppApi().PreviewComboOptimization(mode, taskType);
}

export async function applyComboOptimization(toModel: string, preset: string, updateExisting: boolean): Promise<void> {
  return getAppApi().ApplyComboOptimization(toModel, preset, updateExisting);
}

export async function getComboRouteMetrics(): Promise<any[]> {
  return getAppApi().GetComboRouteMetrics();
}

export async function simulateIntentRouting(prompt: string, model: string): Promise<any> {
  return getAppApi().SimulateIntentRouting(prompt, model);
}

export async function getIntentScenarioStats(): Promise<any[]> {
  return getAppApi().GetIntentScenarioStats();
}

export async function getRoutingInstinct(): Promise<Record<string, any>> {
  return getAppApi().GetRoutingInstinct();
}

export async function getStandingSummary(): Promise<Record<string, any>> {
  return getAppApi().GetStandingSummary();
}

export async function getFactProjects(): Promise<string[]> {
  return getAppApi().GetFactProjects();
}

export async function getProjectFacts(project: string): Promise<any[]> {
  return getAppApi().GetProjectFacts(project);
}

export async function rebuildProjectFacts(app: string): Promise<Record<string, any>> {
  return getAppApi().RebuildProjectFacts(app);
}

export async function getDefaultComboName(): Promise<string> {
  return getAppApi().GetDefaultComboName();
}

export async function setDefaultComboName(name: string): Promise<void> {
  return getAppApi().SetDefaultComboName(name);
}

export async function getComboByName(name: string): Promise<ModelCombo> {
  return getAppApi().GetComboByName(name);
}

export async function syncOptimizationConfigToCloud(): Promise<void> {
  return getAppApi().SyncOptimizationConfigToCloud();
}

export async function syncOptimizationConfigFromCloud(): Promise<OptimizationConfig | null> {
  return getAppApi().SyncOptimizationConfigFromCloud();
}

export async function fetchModelStats(): Promise<ModelStatsEntry[]> {
  return getAppApi().FetchModelStats();
}

export async function discoverModelsFromURL(modelsURL: string, apiKey: string): Promise<{ models: string[]; total: number }> {
  return getAppApi().FetchModelsFromURL(modelsURL, apiKey);
}

export async function getProviderHealthMetrics(providerId?: string): Promise<ProviderHealthMetric[]> {
  return getAppApi().GetProviderHealthMetrics(providerId);
}

export async function getProviderHealthSummary(): Promise<ProviderHealthSummary[]> {
  return getAppApi().GetProviderHealthSummary();
}

export async function getByokPolicies(): Promise<BYOKPolicy[]> {
  return getAppApi().GetByokPolicies();
}

export async function setByokPolicy(policy: Record<string, any>): Promise<BYOKPolicy> {
  return getAppApi().SetByokPolicy(policy);
}

export async function startMITM(): Promise<void> {
  return getAppApi().StartMITM();
}

export async function stopMITM(): Promise<void> {
  return getAppApi().StopMITM();
}

export async function isMITMRunning(): Promise<boolean> {
  return getAppApi().IsMITMRunning();
}

export async function getMITMStatus(): Promise<MITMStatus> {
  return getAppApi().GetMITMStatus();
}

export async function getMITMRules(): Promise<string[]> {
  return getAppApi().GetMITMRules();
}

export async function addMITMRule(domain: string): Promise<void> {
  return getAppApi().AddMITMRule(domain);
}

export async function removeMITMRule(domain: string): Promise<void> {
  return getAppApi().RemoveMITMRule(domain);
}

export async function getMITMRecentIntercepts(n: number): Promise<Record<string, any>[]> {
  return getAppApi().GetMITMRecentIntercepts(n);
}

export async function getMITMEnvHint(): Promise<Record<string, string>> {
  return getAppApi().GetMITMEnvHint();
}

export async function testMITMDomain(domain: string): Promise<Record<string, any>> {
  return getAppApi().TestMITMDomain(domain);
}

export async function runDiagnostics(): Promise<Record<string, any>> {
  return getAppApi().RunDiagnostics();
}

export async function runDoctor(): Promise<Record<string, any>> {
  return getAppApi().RunDoctor();
}

export async function setTLSFingerprintProfile(profile: string): Promise<void> {
  return getAppApi().SetTLSFingerprintProfile(profile);
}

export async function listEvalSuites(): Promise<Record<string, any>[]> {
  return getAppApi().ListEvalSuites();
}

export async function createEvalSuite(suite: Record<string, any>): Promise<Record<string, any>> {
  return getAppApi().CreateEvalSuite(suite);
}

export async function runEvalSuite(suiteID: string): Promise<Record<string, any>> {
  return getAppApi().RunEvalSuite(suiteID);
}

export async function getEvalScorecard(suiteID: string): Promise<Record<string, any>> {
  return getAppApi().GetEvalScorecard(suiteID);
}

export async function listPlugins(): Promise<Record<string, any>[]> {
  return getAppApi().ListPlugins();
}

export async function setBudgetGuardBlock(block: boolean): Promise<void> {
  return getAppApi().SetBudgetGuardBlock(block);
}

export async function setWebhookNotifyURL(url: string): Promise<void> {
  return getAppApi().SetWebhookNotifyURL(url);
}

export async function togglePlugin(pluginName: string, enabled: boolean): Promise<boolean> {
  return getAppApi().TogglePlugin(pluginName, enabled);
}

export async function getPluginHooks(): Promise<Record<string, any>[]> {
  return getAppApi().GetPluginHooks();
}

export async function getPluginAuditLog(): Promise<Record<string, any>[]> {
  return getAppApi().GetPluginAuditLog();
}

export async function getMITMTargets(): Promise<Record<string, any>[]> {
  return getAppApi().GetMITMTargets();
}

export async function fetchMITMTargetsFromEnterprise(): Promise<Record<string, any>> {
  return getAppApi().FetchMITMTargetsFromEnterprise();
}

export async function getMITMRoutingConfig(): Promise<MITMRoutingConfig> {
  const raw = await getAppApi().GetMITMRoutingConfig();
  return {
    enabled: !!raw?.enabled,
    default_action: (raw?.default_action || "passthrough") as MITMRoutingConfig["default_action"],
    default_combo_name: raw?.default_combo_name || "",
    default_model: raw?.default_model || "",
    security_mode: (raw?.security_mode || "lenient") as MITMRoutingConfig["security_mode"],
    rules: (raw?.rules || []) as MITMRoutingConfig["rules"],
  };
}

export async function setMITMRoutingConfig(cfg: MITMRoutingConfig): Promise<void> {
  return getAppApi().SetMITMRoutingConfig(cfg as unknown as Record<string, any>);
}

export async function getMITMEnterpriseRules(): Promise<Record<string, any>[]> {
  return getAppApi().GetMITMEnterpriseRules();
}

export async function fetchMITMRoutingFromEnterprise(): Promise<Record<string, any>> {
  return getAppApi().FetchMITMRoutingFromEnterprise();
}

export async function searchNotion(apiKey: string, query: string): Promise<Record<string, any>> {
  return getAppApi().SearchNotion(apiKey, query);
}

export async function searchObsidian(apiKey: string, baseURL: string, query: string): Promise<Record<string, any>[]> {
  return getAppApi().SearchObsidian(apiKey, baseURL, query);
}

export async function getPerfAuditReport(): Promise<Record<string, any>> {
  return getAppApi().GetPerfAuditReport();
}

export async function getMCPGatewayTools(): Promise<Record<string, any>[]> {
  return getAppApi().GetMCPGatewayTools();
}

export async function getMCPAuditLog(): Promise<Record<string, any>[]> {
  return getAppApi().GetMCPAuditLog();
}

export async function getLogRotationConfig(): Promise<Record<string, any>> {
  return getAppApi().GetLogRotationConfig();
}

export async function setLogRotationConfig(config: Record<string, any>): Promise<void> {
  return getAppApi().SetLogRotationConfig(config);
}

export async function getCloudSyncStatus(): Promise<Record<string, any>> {
  return getAppApi().GetCloudSyncStatus();
}

// FreeChannelsResponse distinguishes not signed in / fetch failed / empty list.
export interface FreeChannelsResponse {
  logged_in: boolean;
  channels: Record<string, any>[];
  error?: string;
}

// detectRegion derives a rough ISO region from the UI locale (e.g. zh-CN -> CN) so the server can
// apply region/compliance policies (P2-4). It is a hint, never an authorization decision.
export function detectRegion(): string {
  const locale = typeof navigator !== "undefined" ? navigator.language || "" : "";
  const parts = locale.split("-");
  const region = parts.length > 1 ? parts[parts.length - 1] : "";
  return /^[A-Za-z]{2}$/.test(region) ? region.toUpperCase() : "";
}

export async function fetchFreeChannels(region = detectRegion()): Promise<FreeChannelsResponse> {
  return getAppApi().FetchFreeChannels(region);
}

export async function fetchEnterpriseChannels(): Promise<Record<string, any>[]> {
  return getAppApi().FetchEnterpriseChannels();
}

export async function fetchModelCatalog(): Promise<Record<string, any>[]> {
  return getAppApi().FetchModelCatalog();
}

export async function fetchModelIndex(category: string): Promise<Record<string, any>> {
  return getAppApi().FetchModelIndex(category);
}

// trackFunnelEvent records a content-free funnel event; failures are ignored by design.
export async function trackFunnelEvent(event: string, channelID = 0, source = "token_market"): Promise<void> {
  try {
    await getAppApi().TrackFunnelEvent(event, channelID, source);
  } catch {
    // Telemetry must never block the UI.
  }
}

// trackSponsorEvent records one impression or click on a sponsored free channel (P2-2).
export async function trackSponsorEvent(providerID: string, kind: "impression" | "click"): Promise<void> {
  try {
    await getAppApi().TrackSponsorEvent(providerID, kind);
  } catch {
    // Sponsorship telemetry must never block the UI.
  }
}

// FreeChannelRewards is the caller's invite/streak bonus summary (P2-1).
export interface FreeChannelRewards {
  invite_code: string;
  invited?: number;
  earned?: number;
  streak_days?: number;
  bonus?: number;
  breakdown?: Record<string, number>;
  error?: string;
}

export async function getFreeChannelRewards(): Promise<FreeChannelRewards> {
  return (await getAppApi().GetFreeChannelRewards()) as FreeChannelRewards;
}

export async function redeemInviteCode(code: string): Promise<Record<string, any>> {
  return getAppApi().RedeemInviteCode(code);
}

export async function getRateLimitConfig(): Promise<Record<string, any>> {
  return getAppApi().GetRateLimitConfig();
}

export async function setRateLimitConfig(config: Record<string, any>): Promise<void> {
  return getAppApi().SetRateLimitConfig(config);
}

export async function registerMarketNode(
  nodeURL: string,
  models: string[],
  protocols: string[],
): Promise<Record<string, any>> {
  return getAppApi().RegisterMarketNode(nodeURL, models, protocols);
}

export async function registerTunnelMarketNode(
  models: string[],
  protocols: string[],
): Promise<Record<string, any>> {
  return getAppApi().RegisterTunnelMarketNode(models, protocols);
}

export async function setMarketNodeE2ERequired(
  required: boolean,
): Promise<Record<string, any>> {
  return getAppApi().SetMarketNodeE2ERequired(required);
}

export async function setClientTimezone(tz: string): Promise<void> {
  return getAppApi().SetClientTimezone(tz);
}

// ClientMessageItem is one server→client message (private message or
// ad) as delivered by the heartbeat (MSG-4/5, 2026-12-18).
export interface ClientMessageItem {
  id: string;
  kind: string; // dm | ad
  title: string;
  body: string;
  link_url?: string;
  created_at: string;
  expires_at?: string;
  delivered_at?: string;
  read_at?: string;
  dismissed_at?: string;
}

export async function getClientMessages(): Promise<ClientMessageItem[]> {
  return getAppApi().GetClientMessages();
}

export async function getUnreadClientMessageCount(): Promise<number> {
  return getAppApi().GetUnreadClientMessageCount();
}

export async function ackClientMessage(id: string, action: "read" | "dismiss"): Promise<void> {
  return getAppApi().AckClientMessage(id, action);
}

export async function getMarketNodeStatus(): Promise<Record<string, any>> {
  return getAppApi().GetMarketNodeStatus();
}

export async function disableMarketNode(): Promise<void> {
  return getAppApi().DisableMarketNode();
}

export async function getSecurityConfig(): Promise<SecurityConfig> {
  return getAppApi().GetSecurityConfig();
}

export async function setSecurityConfig(cfg: SecurityConfig): Promise<void> {
  return getAppApi().SetSecurityConfig(cfg);
}

export async function getSemanticRouting(): Promise<SemanticRoutingConfig> {
  return getAppApi().GetSemanticRouting();
}

export async function setSemanticRouting(cfg: SemanticRoutingConfig): Promise<void> {
  return getAppApi().SetSemanticRouting(cfg);
}

export async function getGuardrailHits(limit: number): Promise<GuardrailHit[]> {
  return getAppApi().GetGuardrailHits(limit);
}

export async function getResponseCacheConfig(): Promise<ResponseCacheConfig> {
  return getAppApi().GetResponseCacheConfig();
}

export async function setResponseCacheConfig(cfg: ResponseCacheConfig): Promise<void> {
  return getAppApi().SetResponseCacheConfig(cfg);
}

export async function getResponseCacheStats(): Promise<ResponseCacheStats> {
  return getAppApi().GetResponseCacheStats();
}

export async function resetResponseCache(): Promise<void> {
  return getAppApi().ResetResponseCache();
}
