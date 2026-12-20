package main

import (
	"context"
	"fmt"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
	"github.com/SeasAGI/SeasAGI-Client/internal/builtins"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/configio"
	"github.com/SeasAGI/SeasAGI-Client/internal/deeplink"
	"github.com/SeasAGI/SeasAGI-Client/internal/discovery"
	"github.com/SeasAGI/SeasAGI-Client/internal/entitlement"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/localtoken"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/mcp"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
	"github.com/SeasAGI/SeasAGI-Client/internal/optimizer"
	"github.com/SeasAGI/SeasAGI-Client/internal/perf"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/presets"
	"github.com/SeasAGI/SeasAGI-Client/internal/prompts"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/routerbench"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
	"github.com/SeasAGI/SeasAGI-Client/internal/rtk"
	"github.com/SeasAGI/SeasAGI-Client/internal/sessions"
	"github.com/SeasAGI/SeasAGI-Client/internal/skills"
	"github.com/SeasAGI/SeasAGI-Client/internal/summary"
	"github.com/SeasAGI/SeasAGI-Client/internal/sync"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

func mustHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/tmp"
	}
	return home
}

type App struct {
	ctx             context.Context
	authSvc         *auth.Service
	entitlementSvc  *entitlement.Service
	configSvc       *config.Service
	gatewaySvc      *gateway.Service
	logSvc          *logs.Service
	discoverySvc    *discovery.Service
	mcpSvc          *mcp.Service
	promptsSvc      *prompts.Service
	skillsSvc       *skills.Service
	usageSvc        *usage.Service
	optimizerSvc    *optimizer.Service
	deeplinkMgr     *deeplink.Manager
	presetsSvc      *presets.Service
	syncMgr         *sync.Manager
	sessionsSvc     *sessions.Service
	configioSvc     *configio.Service
	localTokenStore *localtoken.Store
	mitmMgr         *mitm.Manager
	logRotator      *logging.LogRotator
	mcpServer       *mcp.GatewayServer
	mcpUpstream     *mcp.Manager
	perfAuditor     *perf.Auditor
	// pricingSyncer keeps runtime model prices (models.dev) fresh; nil when not wired.
	pricingSyncer *usage.PricingSyncer
	// pluginRegistry is the process-level plugin registry: the plugin page's listing and enable/disable operations must use the same instance,
	// otherwise creating a new registry on each call leaves the page permanently empty and toggles falsely "succeed".
	pluginRegistry *plugin.Registry
	// grantNotifier is injected by the tray and used for subscription expiry/exhaustion reminders (R1-2).
	grantNotifier func(title, body string)
	// grantWatcherRunning ensures only one goroutine polls the subscription status.
	grantWatcherRunning int32
	// TM-4/TM-6/TM-7 runtime state: tunnel lifecycle + reporter.
	tunnelMu          stdsync.Mutex
	tunnelCancel      context.CancelFunc
	reporterRunning   int32
	reportWindowStart time.Time
	clientTimezone    string
	// MSG-4 (2026-12-18): standalone 10-minute heartbeat loop and
	// the server→client message inbox cache it fills.
	heartbeatRunning int32
	msgMu            stdsync.Mutex
	msgInbox         []ClientMessage
	// routerBenchStore persists RouterBench rows (P1-1); never used for live routing.
	routerBenchStore *routerbench.Store
}

func NewApp(
	authSvc *auth.Service,
	configSvc *config.Service,
	gatewaySvc *gateway.Service,
	logSvc *logs.Service,
	discoverySvc *discovery.Service,
	mcpSvc *mcp.Service,
	promptsSvc *prompts.Service,
	skillsSvc *skills.Service,
	usageSvc *usage.Service,
	optimizerSvc *optimizer.Service,
	deeplinkMgr *deeplink.Manager,
	presetsSvc *presets.Service,
	syncMgr *sync.Manager,
	sessionsSvc *sessions.Service,
	configioSvc *configio.Service,
	localTokenStore *localtoken.Store,
) *App {
	app := &App{
		authSvc:          authSvc,
		configSvc:        configSvc,
		gatewaySvc:       gatewaySvc,
		logSvc:           logSvc,
		discoverySvc:     discoverySvc,
		mcpSvc:           mcpSvc,
		promptsSvc:       promptsSvc,
		skillsSvc:        skillsSvc,
		usageSvc:         usageSvc,
		optimizerSvc:     optimizerSvc,
		deeplinkMgr:      deeplinkMgr,
		presetsSvc:       presetsSvc,
		syncMgr:          syncMgr,
		sessionsSvc:      sessionsSvc,
		configioSvc:      configioSvc,
		localTokenStore:  localTokenStore,
		mcpServer:        mcp.NewGatewayServer(),
		mcpUpstream:      mcp.NewManager(),
		perfAuditor:      perf.NewAuditor(),
		pluginRegistry:   plugin.NewRegistry(),
		routerBenchStore: &routerbench.Store{Path: routerbench.DefaultPath()},
	}
	// ENH-9 T1: wire upstream MCP tool injection into the gateway.
	if gatewaySvc != nil {
		gatewaySvc.SetMCPToolProvider(func() []map[string]any {
			app.mcpUpstream.SetServers(app.mcpSvc.ListServers())
			return app.mcpUpstream.AggregatedTools(context.Background())
		})
		// The plugin hooks and the plugin management page share the same registry instance, so enabling/disabling takes effect on gateway forwarding immediately.
		gatewaySvc.SetPluginRegistry(app.pluginRegistry)
	}
	// Built-in plugins (Plugin Management page): thin adapters over existing
	// subsystems, registered once here so the page, the gateway gates and
	// the MCP list_plugins tool all see the same set.
	builtins.RegisterAll(app.pluginRegistry, builtins.Deps{Config: configSvc, Usage: usageSvc})
	// MAG-11: MCP tool calls are recorded in the unified usage stream so tool
	// usage is observable next to model usage. Both the built-in server and the
	// upstream manager own a router; install the bridge on each.
	if app.usageSvc != nil {
		recorder := mcp.UsageServiceRecorder(app.usageSvc)
		app.mcpServer.Router().SetUsageRecorder(recorder)
		app.mcpUpstream.Router().SetUsageRecorder(recorder)
	}
	return app
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// Push in-flight request traces to the log page (no-op without a Wails runtime context).
	a.startLiveTraceStream(ctx)
	auth.SetPlatformAPIBaseURL(a.configSvc.GetPlatformAPIBaseURL())
	// Restore the already signature-verified entitlement cache first, so paid capabilities remain usable on offline startup; the frontend then refreshes on demand.
	a.initEntitlement()
	a.restoreMarketNode()
	// Apply the persisted TLS fingerprint profile (empty = Go default).
	_ = providers.SetTLSFingerprint(a.configSvc.GetConfig().TLSFingerprintProfile)
}

func (a *App) GetAppInfo() map[string]any {
	return map[string]any{
		"name":    "SeasAGI",
		"version": buildinfo.Version,
	}
}

func (a *App) SelectDirectory() string {
	result, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select Directory",
	})
	if err != nil {
		return ""
	}
	return result
}

func (a *App) CopyToClipboard(text string) {
	runtime.ClipboardSetText(a.ctx, text)
}

func (a *App) ShowMessage(title, message string) {
	_, _ = runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:    runtime.InfoDialog,
		Title:   title,
		Message: message,
	})
}

func (a *App) ConfirmAction(title, message string) bool {
	result, err := runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{"Yes", "No"},
		DefaultButton: "No",
	})
	if err != nil {
		return false
	}
	return result == "Yes"
}

func (a *App) OpenInBrowser(url string) {
	runtime.BrowserOpenURL(a.ctx, url)
}

// SimulateIntentRouting is the intent prediction lab (M4.4): runs intent detection + routing
// resolution on the given prompt and only returns the decision result without issuing any
// upstream request. An empty model has the same semantics as the gateway (default Combo).
func (a *App) SimulateIntentRouting(prompt string, model string) map[string]any {
	intent := routing.DetectIntent([]map[string]interface{}{{"role": "user", "content": prompt}})
	result := map[string]any{
		"intent": map[string]any{
			"task_type":      intent.TaskType,
			"scenario":       intent.Scenario,
			"required_iq":    intent.RequiredIQ,
			"security_level": intent.SecurityLevel,
			"tags":           intent.Tags,
			"confidence":     intent.Confidence,
		},
	}
	if model == "" {
		model = a.configSvc.GetDefaultComboName()
	}
	resolver := routing.NewResolver(a.configSvc)
	planName, steps, err := resolver.ResolveChatPlan(model, intent.TaskType, intent)
	if err != nil {
		result["error"] = err.Error()
		return result
	}
	stepList := make([]map[string]any, 0, len(steps))
	for i, step := range steps {
		stepList = append(stepList, map[string]any{
			"order":          i + 1,
			"channel_id":     step.Channel.ChannelID,
			"channel_name":   step.Channel.DisplayName,
			"upstream_model": step.UpstreamModel,
			"step_role":      step.StepRole,
		})
	}
	result["model"] = model
	result["plan_name"] = planName
	result["steps"] = stepList
	return result
}

// GetIntentScenarioStats returns the intent scenario distribution statistics (M4.5).
func (a *App) GetIntentScenarioStats() []map[string]any {
	return a.logSvc.GetIntentScenarioStats()
}

// GetRoutingInstinct returns the routing-instinct table (channel ×
// scenario performance distilled from recent request logs, with sample
// sizes and Wilson confidence) plus per-scenario channel suggestions.
// Suggest mode only: nothing here changes routing automatically.
func (a *App) GetRoutingInstinct() map[string]any {
	entries, err := a.logSvc.ListLogs(500, 0)
	if err != nil {
		return map[string]any{"stats": []routing.ChannelScenarioStat{}, "suggestions": map[string][]routing.ChannelScenarioStat{}}
	}
	stats := routing.BuildInstinct(entries)
	suggestions := make(map[string][]routing.ChannelScenarioStat)
	for _, st := range stats {
		if _, done := suggestions[st.Scenario]; done {
			continue
		}
		if ranked := routing.SuggestForScenario(stats, st.Scenario, 5); len(ranked) > 0 {
			suggestions[st.Scenario] = ranked
		}
	}
	return map[string]any{"stats": stats, "suggestions": suggestions}
}

// GetStandingSummary returns the standing summary snapshot: channel
// health profiles and the user preference profile, each with its
// evidence counts and the snapshot's generation time. The snapshot is
// shared (UI and routing read the same one) and refreshes at most once
// a minute through summary.DefaultStore.
func (a *App) GetStandingSummary() summary.Summary {
	return summary.DefaultStore().Get(func() ([]logs.RequestLog, []routing.ChannelScenarioStat) {
		entries, err := a.logSvc.ListLogs(500, 0)
		if err != nil {
			return nil, nil
		}
		return entries, routing.BuildInstinct(entries)
	})
}

// GetCloudSyncStatus returns the cloud sync status (version hash and conflicts are computed from the real local config).
func (a *App) GetCloudSyncStatus() map[string]any {
	homeDir, _ := os.UserHomeDir()
	localDir := filepath.Join(homeDir, ".seasagi")

	conflicts := a.detectSyncConflicts()
	conflictItems := make([]map[string]any, 0, len(conflicts))
	for _, c := range conflicts {
		conflictItems = append(conflictItems, map[string]any{
			"type":   c.Type,
			"detail": strings.Join(c.Conflicts, ", "),
		})
	}

	st := a.syncMgr.GetStatus()
	return map[string]any{
		// sync.Manager's Push/Pull does not currently sign the sync payload with HMAC, so report false honestly.
		"hmac_enabled":   false,
		"version_hash":   syncPayloadVersionHash(localDir),
		"last_sync":      st.LastSyncTime,
		"status":         st.Status,
		"error":          st.Error,
		"conflicts":      conflictItems,
		"conflict_count": len(conflictItems),
	}
}

// syncPayloadVersionHash computes a deterministic version hash over the sync payload (local config files managed by sync.Manager); returns an empty string when there are no files.
func syncPayloadVersionHash(localDir string) string {
	files := []string{"mcp_servers.json", "prompt_presets.json", "skills.json", "usage_records.json"}
	var buf []byte
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(localDir, name))
		if err != nil {
			continue
		}
		buf = append(buf, []byte(name)...)
		buf = append(buf, data...)
	}
	if len(buf) == 0 {
		return ""
	}
	return sync.ComputeVersionHash(buf)
}

// detectSyncConflicts performs referential integrity conflict detection against the current channel / combo config.
func (a *App) detectSyncConflicts() []sync.ConflictResult {
	channels, _ := a.configSvc.ListChannels()
	providerConns := make([]map[string]interface{}, 0, len(channels))
	for _, ch := range channels {
		models := make([]interface{}, 0, len(ch.Models))
		for _, m := range ch.Models {
			models = append(models, m)
		}
		providerConns = append(providerConns, map[string]interface{}{
			"channel_id": ch.ChannelID,
			"models":     models,
		})
	}

	combos := a.configSvc.ListModelCombos()
	comboItems := make([]map[string]interface{}, 0, len(combos))
	for _, c := range combos {
		steps := make([]interface{}, 0, len(c.Steps))
		for _, s := range c.Steps {
			steps = append(steps, map[string]interface{}{"channel_id": s.ChannelID})
		}
		comboItems = append(comboItems, map[string]interface{}{"steps": steps})
	}

	return sync.DetectConflicts(&sync.ConfigBundle{
		ProviderConns: providerConns,
		Combos:        comboItems,
	})
}

func (a *App) GetProviderHealthMetrics(providerId string) []map[string]any {
	return a.authSvc.FetchProviderHealthMetrics(providerId)
}

func (a *App) GetProviderHealthSummary() []map[string]any {
	return a.authSvc.FetchProviderHealthSummary()
}

func (a *App) GetByokPolicies() []map[string]any {
	return a.authSvc.FetchByokPolicies()
}

func (a *App) SetByokPolicy(policy map[string]any) map[string]any {
	result, _ := a.authSvc.CreateByokPolicy(policy)
	return result
}

func (a *App) GetAppConfig() config.AppConfig {
	return a.configSvc.GetConfig()
}

// SetRTKSettings saves the RTK token compression and Caveman output trimming settings, and hot-updates the gateway pipeline.
func (a *App) SetRTKSettings(rtkEnabled bool, rtkMaxOutputChars int, cavemanEnabled bool, cavemanStyle string) error {
	// An empty string is allowed (keep the existing value/default); a non-empty value must be one of the four styles to avoid silent degradation during injection
	if cavemanStyle != "" && !rtk.IsValidCavemanStyle(cavemanStyle) {
		return fmt.Errorf("invalid caveman style: %q (supported: concise, brief, minimal, terse)", cavemanStyle)
	}
	if err := a.configSvc.SetRTKConfig(rtkEnabled, rtkMaxOutputChars); err != nil {
		return err
	}
	if err := a.configSvc.SetCavemanConfig(cavemanEnabled, cavemanStyle); err != nil {
		return err
	}
	if a.gatewaySvc != nil {
		a.gatewaySvc.SetRTKConfig(rtkEnabled, rtkMaxOutputChars)
	}
	return nil
}

// SetContextCompactSettings saves the session context compaction switch/budgets and hot-updates the gateway.
func (a *App) SetContextCompactSettings(enabled bool, maxTokens, userTokens, toolTokens int) error {
	if err := a.configSvc.SetContextCompactConfig(enabled, maxTokens, userTokens, toolTokens); err != nil {
		return err
	}
	if a.gatewaySvc != nil {
		a.gatewaySvc.SetContextCompactConfig(enabled, maxTokens, userTokens, toolTokens)
	}
	return nil
}

// GetContextCompactStats returns the accumulated session-compaction counters (no prompt content).
func (a *App) GetContextCompactStats() map[string]any {
	if a.gatewaySvc == nil {
		return map[string]any{"passes": 0, "summarized": 0, "tokens_saved": 0, "last_saved_percent": 0}
	}
	st := a.gatewaySvc.GetContextCompactStats()
	return map[string]any{
		"passes":             st.Passes,
		"summarized":         st.Summarized,
		"tokens_saved":       st.TokensSaved,
		"last_saved_percent": st.LastSavedPct,
	}
}

// QuitApp is the settings page "Quit" button: sets the quit flag and actually exits the app (stops the gateway and background residency).
func (a *App) QuitApp() {
	atomic.StoreInt32(&quitting, 1)
	runtime.Quit(a.ctx)
}

func (a *App) GetPlatformAPIBaseURL() string {
	return a.configSvc.GetPlatformAPIBaseURL()
}

func (a *App) SetPlatformAPIBaseURL(url string) error {
	if url == "" {
		return fmt.Errorf("platform API base URL cannot be empty")
	}
	// The platform token is sent with every request, so the URL must be HTTPS (http allowed only for loopback) and must not point to a link-local address (CL-S19).
	if err := urlguard.ValidateSecureURL(url, true); err != nil {
		return err
	}
	if u, err := neturl.Parse(url); err != nil {
		return fmt.Errorf("invalid platform API base URL: %w", err)
	} else if err := urlguard.RejectLinkLocalHost(u.Host); err != nil {
		return err
	}
	if err := a.configSvc.SetPlatformAPIBaseURL(url); err != nil {
		return err
	}
	auth.SetPlatformAPIBaseURL(url)
	return nil
}

func (a *App) ListLogs(limit, offset int) ([]logs.RequestLog, error) {
	return a.logSvc.ListLogs(limit, offset)
}

func (a *App) ListLogsFiltered(limit, offset int, status, channelID, timeFrom, timeTo, keyword string) ([]logs.RequestLog, error) {
	return a.logSvc.ListLogsFiltered(limit, offset, status, channelID, timeFrom, timeTo, keyword)
}

func (a *App) ClearLogs() error {
	return a.logSvc.ClearLogs()
}

func (a *App) UpdateRoutingSettings(strategy string, stickyUses int) error {
	return a.configSvc.UpdateRoutingSettings(strategy, stickyUses)
}
