package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/builtins"
	"github.com/SeasAGI/SeasAGI-Client/internal/doctor"
	"github.com/SeasAGI/SeasAGI-Client/internal/eval"
	"github.com/SeasAGI/SeasAGI-Client/internal/factbase"
	"github.com/SeasAGI/SeasAGI-Client/internal/integration"
	"github.com/SeasAGI/SeasAGI-Client/internal/mcp"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
	"github.com/SeasAGI/SeasAGI-Client/internal/network"
	"github.com/SeasAGI/SeasAGI-Client/internal/perf"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/presets"
	"github.com/SeasAGI/SeasAGI-Client/internal/prompts"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/sessions"
	"github.com/SeasAGI/SeasAGI-Client/internal/skills"
	"github.com/SeasAGI/SeasAGI-Client/internal/sync"
	tlsfp "github.com/SeasAGI/SeasAGI-Client/internal/tls"
	"github.com/SeasAGI/SeasAGI-Client/internal/toolsetup"
	"github.com/SeasAGI/SeasAGI-Client/internal/tunnel"
	"github.com/SeasAGI/SeasAGI-Client/internal/updater"
)

// === UI-Batch 1: Diagnostics Center ===
// RunDiagnostics is defined earlier

// === UI-Batch 2: Eval panel ===

// ListEvalSuites lists all Eval test suites.
func (a *App) ListEvalSuites() []map[string]any {
	store := eval.NewStore(filepath.Join(mustHomeDir(), ".seasagi", "eval"))
	suites, err := store.ListSuites()
	if err != nil {
		return []map[string]any{}
	}
	result := make([]map[string]any, 0, len(suites))
	for _, s := range suites {
		result = append(result, map[string]any{
			"id":          s.ID,
			"name":        s.Name,
			"description": s.Description,
			"target_type": string(s.TargetType),
			"target_ref":  s.TargetRef,
			"cases_count": len(s.Cases),
			"created_at":  s.CreatedAt,
		})
	}
	return result
}

// CreateEvalSuite creates an Eval test suite.
func (a *App) CreateEvalSuite(suite map[string]any) map[string]any {
	store := eval.NewStore(filepath.Join(mustHomeDir(), ".seasagi", "eval"))

	id, _ := suite["id"].(string)
	if id == "" {
		id = fmt.Sprintf("suite-%d", time.Now().UnixNano())
	}
	name, _ := suite["name"].(string)
	desc, _ := suite["description"].(string)
	targetType := eval.TargetSuiteDefault
	if t, ok := suite["target_type"].(string); ok {
		targetType = eval.TargetType(t)
	}
	targetRef, _ := suite["target_ref"].(string)

	cases := []eval.EvalCase{}
	if rawCases, ok := suite["cases"].([]any); ok {
		for _, raw := range rawCases {
			c, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			caseID, _ := c["id"].(string)
			caseName, _ := c["name"].(string)
			prompt, _ := c["prompt"].(string)
			expected, _ := c["expected"].(string)
			match := eval.MatchContains
			if m, ok := c["match"].(string); ok {
				match = eval.MatchStrategy(m)
			}
			cases = append(cases, eval.EvalCase{
				ID:       caseID,
				Name:     caseName,
				Prompt:   prompt,
				Expected: expected,
				Match:    match,
			})
		}
	}

	s := &eval.EvalSuite{
		ID:          id,
		Name:        name,
		Description: desc,
		TargetType:  targetType,
		TargetRef:   targetRef,
		Cases:       cases,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	if err := store.SaveSuite(s); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return map[string]any{"id": id, "status": "created"}
}

// RunEvalSuite runs the specified Eval test suite.
func (a *App) RunEvalSuite(suiteID string) map[string]any {
	store := eval.NewStore(filepath.Join(mustHomeDir(), ".seasagi", "eval"))
	suite, err := store.LoadSuite(suiteID)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}

	// Resolve the eval target: an explicitly specified model/combo in the suite takes priority, otherwise fall back to the default Combo / default model.
	targetModel := strings.TrimSpace(suite.TargetRef)
	if targetModel == "" {
		cfg := a.configSvc.GetConfig()
		targetModel = cfg.DefaultComboName
		if targetModel == "" {
			targetModel = cfg.DefaultModel
		}
	}
	if targetModel == "" {
		return map[string]any{"error": "未配置评测目标：请先在设置中选择默认模型，或在测试套件中指定 target_ref"}
	}

	// Real execution: each case goes through the local gateway (or Grant relay) once, takes the real model output, and then asserts.
	executor := func(prompt string, timeout int) (string, error) {
		if timeout <= 0 {
			timeout = 30
		}
		type outcome struct {
			text string
			err  error
		}
		ch := make(chan outcome, 1)
		go func() {
			res, callErr := a.ChatCompletion([]map[string]any{{"role": "user", "content": prompt}}, targetModel)
			if callErr != nil {
				ch <- outcome{err: callErr}
				return
			}
			if status, ok := res["_gateway_status"].(int); ok && status >= 400 {
				ch <- outcome{err: fmt.Errorf("网关返回 HTTP %d：%s", status, extractEvalOutput(res))}
				return
			}
			ch <- outcome{text: extractEvalOutput(res)}
		}()
		select {
		case out := <-ch:
			return out.text, out.err
		case <-time.After(time.Duration(timeout) * time.Second):
			return "", fmt.Errorf("评测用例超时（%ds）", timeout)
		}
	}

	runner := eval.NewRunner(executor)
	run, err := runner.RunSuite(suite)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	run.TargetRef = targetModel

	if err := store.SaveRun(run); err != nil {
		return map[string]any{"error": fmt.Sprintf("保存评测结果失败：%v", err)}
	}
	return map[string]any{
		"id":          run.ID,
		"target":      targetModel,
		"total":       run.Total,
		"passed":      run.Passed,
		"failed":      run.Failed,
		"errors":      run.Errors,
		"pass_rate":   run.PassRate,
		"avg_latency": run.AvgLatencyMs,
	}
}

// extractEvalOutput extracts the first assistant text from an OpenAI-compatible response.
// When it cannot be taken, it falls back to the JSON text so the contains/exact assertion is at least based on the real response rather than an empty string.
func extractEvalOutput(res map[string]any) string {
	if res == nil {
		return ""
	}
	if choices, ok := res["choices"].([]any); ok && len(choices) > 0 {
		if first, ok := choices[0].(map[string]any); ok {
			if msg, ok := first["message"].(map[string]any); ok {
				if content, ok := msg["content"].(string); ok {
					return content
				}
			}
			if text, ok := first["text"].(string); ok {
				return text
			}
		}
	}
	if b, err := json.Marshal(res); err == nil {
		return string(b)
	}
	return ""
}

// GetEvalScorecard gets the Eval scorecard.
func (a *App) GetEvalScorecard(suiteID string) map[string]any {
	store := eval.NewStore(filepath.Join(mustHomeDir(), ".seasagi", "eval"))
	runs, err := store.ListRunsBySuite(suiteID)
	if err != nil || len(runs) == 0 {
		return map[string]any{"error": "no runs found"}
	}
	scorecard := eval.GenerateScorecard(runs[0])
	return map[string]any{
		"suite_id":     scorecard.SuiteID,
		"pass_rate":    scorecard.PassRate,
		"total":        scorecard.Total,
		"passed":       scorecard.Passed,
		"failed":       scorecard.Failed,
		"avg_latency":  scorecard.AvgLatencyMs,
		"generated_at": scorecard.GeneratedAt,
	}
}

// === UI-Batch 3: Plugin management page ===

// pluginReg returns the process-level plugin registry. NewApp has already initialized it; this fallback avoids a nil pointer.
func (a *App) pluginReg() *plugin.Registry {
	if a.pluginRegistry == nil {
		a.pluginRegistry = plugin.NewRegistry()
	}
	return a.pluginRegistry
}

// ListPlugins lists all registered plugins, merged with the built-in
// catalog metadata (config editor kind, hook list, default state) the
// Plugin Management page needs to render each plugin's card.
func (a *App) ListPlugins() []map[string]any {
	plugins := a.pluginReg().ListPlugins()
	catalog := make(map[string]builtins.Info, len(builtins.Catalog()))
	for _, info := range builtins.Catalog() {
		catalog[info.Name] = info
	}
	result := make([]map[string]any, 0, len(plugins))
	for _, p := range plugins {
		entry := map[string]any{
			"name":     p.Name,
			"priority": p.Priority,
			"enabled":  p.Enabled,
			"builtin":  false,
		}
		if info, ok := catalog[p.Name]; ok {
			entry["builtin"] = true
			entry["config_kind"] = info.ConfigKind
			entry["hooks"] = info.Hooks
			entry["default_enabled"] = info.DefaultEnabled
		}
		result = append(result, entry)
	}
	return result
}

// TogglePlugin enables/disables a plugin and persists the choice. For
// context-compact / output-trim the toggle also drives the RTK / Caveman
// execution config, so the gateway pipeline and the plugin switch can
// never disagree.
func (a *App) TogglePlugin(pluginName string, enabled bool) bool {
	registry := a.pluginReg()
	ok := false
	if enabled {
		ok = registry.Enable(pluginName)
	} else {
		ok = registry.Disable(pluginName)
	}
	if !ok {
		return false
	}
	if a.configSvc != nil {
		_ = a.configSvc.SetPluginEnabled(pluginName, enabled)
		cfg := a.configSvc.GetConfig()
		switch pluginName {
		case plugin.NameContextCompact:
			_ = a.SetRTKSettings(enabled, cfg.RTKMaxOutputChars, cfg.CavemanEnabled, cfg.CavemanStyle)
			// The context-compact plugin covers both context mechanisms:
			// RTK tool-result compression and session compaction.
			_ = a.SetContextCompactSettings(enabled, cfg.ContextCompactMaxTokens, cfg.ContextCompactUserTokens, cfg.ContextCompactToolTokens)
		case plugin.NameOutputTrim:
			_ = a.SetRTKSettings(cfg.RTKEnabled, cfg.RTKMaxOutputChars, enabled, cfg.CavemanStyle)
		}
	}
	return true
}

// SetBudgetGuardBlock persists the budget-guard plugin's blocking mode.
func (a *App) SetBudgetGuardBlock(block bool) error {
	return a.configSvc.SetBudgetGuardBlock(block)
}

// SetWebhookNotifyURL persists the webhook-notify plugin's target URL.
func (a *App) SetWebhookNotifyURL(rawURL string) error {
	return a.configSvc.SetWebhookNotifyURL(rawURL)
}

// GetPluginHooks lists every built-in Hook event with its registered
// handler count and handler plugin names (events with no handlers are
// included, so the page can show the full 14-event surface).
func (a *App) GetPluginHooks() []map[string]any {
	registry := a.pluginReg()

	result := make([]map[string]any, 0, len(plugin.BuiltinEvents))
	for _, event := range plugin.BuiltinEvents {
		hooks := registry.GetHooks(event)
		names := make([]string, 0, len(hooks))
		for _, h := range hooks {
			names = append(names, h.PluginName)
		}
		result = append(result, map[string]any{
			"event":      string(event),
			"hook_count": len(hooks),
			"plugins":    names,
		})
	}
	return result
}

// GetPluginAuditLog gets the plugin audit log.
func (a *App) GetPluginAuditLog() []map[string]any {
	entries := a.pluginReg().GetAuditLog()
	result := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		result = append(result, map[string]any{
			"plugin":    e.Plugin,
			"action":    e.Action,
			"timestamp": e.Timestamp,
		})
	}
	return result
}

// SearchNotion searches pages and databases in Notion.
func (a *App) SearchNotion(apiKey, query string) map[string]any {
	if apiKey == "" {
		return map[string]any{"error": "API key is required"}
	}
	client := integration.NewNotionClient(apiKey)
	result, err := client.SearchPagesAndDatabases(query, 10)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return result
}

// SearchObsidian searches notes in the Obsidian vault.
func (a *App) SearchObsidian(apiKey, baseURL, query string) []map[string]any {
	if apiKey == "" {
		return []map[string]any{{"error": "API key is required"}}
	}
	client := integration.NewObsidianClient(apiKey, baseURL)
	results, err := client.SimpleSearch(query, "100")
	if err != nil {
		return []map[string]any{{"error": err.Error()}}
	}
	return results
}

// === UI-Batch 6: Performance audit + MCP Gateway ===

// GetPerfAuditReport generates a performance audit report: merges real gateway request latency, Go runtime metrics, and recorded audit findings.
// It previously returned only empty Auditor data (nothing ever wrote to it), so the page was always 0.
func (a *App) GetPerfAuditReport() map[string]any {
	const slowRequestMs = 2000
	const maxSlowFindings = 20

	report := a.perfAuditor.GenerateReport()
	findings := append([]perf.Finding(nil), report.Findings...)

	totalRequests, slowRequests := 0, 0
	if a.logSvc != nil {
		if entries, err := a.logSvc.ListLogs(500, 0); err == nil {
			totalRequests = len(entries)
			for _, entry := range entries {
				if entry.DurationMs < slowRequestMs {
					continue
				}
				slowRequests++
				if len(findings) >= len(report.Findings)+maxSlowFindings {
					continue
				}
				findings = append(findings, perf.Finding{
					ID:       fmt.Sprintf("slow-request-%d", slowRequests),
					Category: "request_latency",
					Title:    "Slow Gateway Request",
					Description: fmt.Sprintf("%s via %s took %.0fms (status %s)",
						entry.LogicalModelName, entry.ChannelID, entry.DurationMs, entry.Status),
					Effort: 2,
					Impact: 3,
					Score:  6,
				})
			}
		}
	}

	// Runtime metrics: goroutine leaks and heap growth are the two most common hidden performance issues.
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	goroutines := runtime.NumGoroutine()
	if goroutines > 500 {
		findings = append(findings, perf.Finding{
			ID:          "goroutine-high",
			Category:    "goroutine",
			Title:       "High Goroutine Count",
			Description: fmt.Sprintf("%d goroutines running, check for leaked background workers", goroutines),
			Effort:      3,
			Impact:      4,
			Score:       12,
		})
	}
	if memStats.Alloc > 768<<20 {
		findings = append(findings, perf.Finding{
			ID:          "memory-high",
			Category:    "memory",
			Title:       "High Heap Allocation",
			Description: fmt.Sprintf("heap allocation reached %.0f MB", float64(memStats.Alloc)/(1<<20)),
			Effort:      3,
			Impact:      4,
			Score:       12,
		})
	}

	sort.Slice(findings, func(i, j int) bool { return findings[i].Score > findings[j].Score })

	return map[string]any{
		"total_findings":   len(findings),
		"slow_queries":     report.SlowQueries,
		"total_db_queries": report.TotalDBQueries,
		"slow_requests":    slowRequests,
		"total_requests":   totalRequests,
		"goroutine_count":  goroutines,
		"heap_alloc_mb":    float64(memStats.Alloc) / (1 << 20),
		"findings":         findings,
		"generated_at":     time.Now().UTC().Format(time.RFC3339),
	}
}

// GetMCPGatewayTools lists all tools of the MCP Gateway Server.
func (a *App) GetMCPGatewayTools() []map[string]any {
	tools := a.mcpServer.ListTools()
	result := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		result = append(result, map[string]any{
			"name":        tool.Name,
			"description": tool.Description,
		})
	}
	return result
}

// GetMCPAuditLog gets the MCP tool call audit log (from the long-lived Gateway Server instance).
func (a *App) GetMCPAuditLog() []map[string]any {
	entries := a.mcpServer.GetAuditLog()
	result := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		result = append(result, map[string]any{
			"tool_name": e.ToolName,
			"args":      e.Args,
			"success":   e.Success,
			"error":     e.Error,
			"timestamp": e.Timestamp,
		})
	}
	return result
}

func (a *App) CheckUpdate() (map[string]interface{}, error) {
	return updater.CheckUpdate()
}

func (a *App) PerformUpdate() error {
	return updater.PerformUpdate()
}

func (a *App) SetLocale(locale string) error {
	a.configSvc.UpdateSetting("locale", locale)
	return nil
}

func (a *App) GetLocale() string {
	val := a.configSvc.GetSetting("locale")
	if val == "" {
		return "en"
	}
	return val
}

func (a *App) StartTunnel(tunnelType string) error {
	return a.tunnelMgr.Start(a.ctx, tunnel.TunnelType(tunnelType))
}

func (a *App) StopTunnel() error {
	return a.tunnelMgr.Stop()
}

func (a *App) IsTunnelRunning() bool {
	return a.tunnelMgr.IsRunning()
}

func (a *App) GetTunnelStatus() map[string]any {
	return a.tunnelMgr.GetStatus()
}

func (a *App) GetTunnelURL() string {
	return a.tunnelMgr.GetURL()
}

// RegisterMarketNodeViaTunnel is the NAT-traversal path for market nodes:
// it opens a public tunnel to the local gateway (Cloudflare or Tailscale),
// waits for the tunnel's public URL, and registers that URL as the node
// address. A seller behind home or office NAT needs no public IP and no
// manually copied tunnel URL. If a tunnel is already running its URL is
// reused; the tunnel keeps running afterwards because the relay reaches
// the node through it.
func (a *App) RegisterMarketNodeViaTunnel(tunnelType string, models, protocols []string) (map[string]any, error) {
	if !a.tunnelMgr.IsRunning() {
		if err := a.tunnelMgr.Start(a.ctx, tunnel.TunnelType(tunnelType)); err != nil {
			return nil, fmt.Errorf("start tunnel: %w", err)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if url := strings.TrimSpace(a.tunnelMgr.GetURL()); url != "" {
			return a.RegisterMarketNode(url, models, protocols)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("tunnel did not publish a public URL within 30s; check the tunnel and retry")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (a *App) ListMCPServers() []mcp.MCPServer {
	return a.mcpSvc.ListServers()
}

func (a *App) SaveMCPServer(server mcp.MCPServer) error {
	return a.mcpSvc.SaveServer(server)
}

func (a *App) DeleteMCPServer(name string) error {
	return a.mcpSvc.DeleteServer(name)
}

func (a *App) ToggleMCPServer(name string, enabled bool) error {
	return a.mcpSvc.ToggleServer(name, enabled)
}

func (a *App) ListPromptPresets() []prompts.PromptPreset {
	return a.promptsSvc.ListPresets()
}

func (a *App) SavePromptPreset(preset prompts.PromptPreset) error {
	return a.promptsSvc.SavePreset(preset)
}

func (a *App) DeletePromptPreset(name, targetApp string) error {
	return a.promptsSvc.DeletePreset(name, targetApp)
}

func (a *App) ApplyPromptPreset(name, targetApp string) error {
	return a.promptsSvc.ApplyPreset(name, targetApp)
}

func (a *App) ReadCurrentPrompt(targetApp string) (string, error) {
	return a.promptsSvc.ReadCurrentPrompt(targetApp)
}

func (a *App) ListSkills() []skills.Skill {
	return a.skillsSvc.ListSkills()
}

func (a *App) InstallSkillFromGitHub(repoURL, name string) error {
	return a.skillsSvc.InstallFromGitHub(repoURL, name)
}

func (a *App) InstallSkillFromLocal(srcPath, name string) error {
	return a.skillsSvc.InstallFromLocal(srcPath, name)
}

func (a *App) UninstallSkill(name string) error {
	return a.skillsSvc.UninstallSkill(name)
}

func (a *App) ToggleSkill(name string, enabled bool) error {
	return a.skillsSvc.ToggleSkill(name, enabled)
}

func (a *App) ScanSkillsDir() ([]skills.Skill, error) {
	return a.skillsSvc.ScanSkillsDir()
}

func (a *App) ListProviderPresets() []presets.ProviderPreset {
	return a.presetsSvc.ListPresets()
}

func (a *App) ListPresetsByCategory(category string) []presets.ProviderPreset {
	return a.presetsSvc.ListByCategory(category)
}

func (a *App) GetPresetByName(name string) *presets.ProviderPreset {
	return a.presetsSvc.GetByName(name)
}

func (a *App) ImportCustomPreset(data []byte) error {
	return a.presetsSvc.ImportCustom(data)
}

// GetTLSFingerprintStatus returns the real effective status of the outbound TLS fingerprint (for display on the diagnostics page).
func (a *App) GetTLSFingerprintStatus() map[string]any {
	profile := a.configSvc.GetConfig().TLSFingerprintProfile
	current := "default"
	if profile != "" {
		current = profile
	}
	return map[string]any{
		"enabled":            profile != "",
		"current_profile":    current,
		"available_profiles": []string{"default", tlsfp.Chrome124.Name, tlsfp.Firefox120.Name},
		"note":               "仅对使用共享出站连接池的执行器生效；Go 标准库无法伪装 TLS 1.3 扩展顺序（完整 JA3/JA4 需 uTLS）",
	}
}

// SetTLSFingerprintProfile switches and persists the outbound TLS fingerprint profile, taking effect on subsequent requests immediately.
func (a *App) SetTLSFingerprintProfile(profile string) error {
	if !providers.SetTLSFingerprint(profile) {
		return fmt.Errorf("unknown TLS fingerprint profile: %q", profile)
	}
	if err := a.configSvc.SetTLSFingerprintProfile(profile); err != nil {
		return err
	}
	return nil
}

// RunDiagnostics runs system diagnostics, checking port/connectivity/certificate/proxy/TLS fingerprint/circuit breaker status.
func (a *App) RunDiagnostics() map[string]any {
	result := map[string]any{
		"port_check":       []map[string]any{},
		"provider_health":  []map[string]any{},
		"mitm_ca_trust":    false,
		"system_proxy":     map[string]any{},
		"egress_ip":        "",
		"tls_fingerprint":  map[string]any{},
		"circuit_breakers": []map[string]any{},
		"timestamp":        time.Now().UTC().Format(time.RFC3339),
	}

	// 1. Port check
	portChecks := []map[string]any{}
	ports := []int{20128, 20129, 8080, 443}
	for _, port := range ports {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		occupied := err == nil
		if occupied {
			conn.Close()
		}
		portChecks = append(portChecks, map[string]any{
			"port":      port,
			"occupied":  occupied,
			"available": !occupied,
		})
	}
	result["port_check"] = portChecks

	// 2. Provider connectivity (reuse ProviderHealthSummary)
	if summaries := a.GetProviderHealthSummary(); len(summaries) > 0 {
		providerHealth := make([]map[string]any, 0, len(summaries))
		for _, s := range summaries {
			providerHealth = append(providerHealth, map[string]any{
				"provider_id":     s["provider_id"],
				"success_rate":    s["success_rate"],
				"avg_latency_ms":  s["avg_latency_ms"],
				"is_circuit_open": s["is_circuit_open"],
				"total_requests":  s["total_requests"],
			})
		}
		result["provider_health"] = providerHealth
	}

	// 3. MITM CA trust status
	if a.mitmMgr != nil {
		status := a.mitmMgr.GetStatus()
		systemProxyActive := status.SystemProxy
		if setter := network.NewSystemProxySetter(); setter != nil {
			if active, err := setter.IsActive(); err == nil {
				systemProxyActive = active
			}
		}
		result["mitm_ca_trust"] = status.CATrusted
		result["mitm_ca_installed"] = status.CAInstalled
		result["system_proxy"] = map[string]any{
			"active":       systemProxyActive,
			"residual":     systemProxyActive && status.State != mitm.StateRunning,
			"mitm_running": status.State == mitm.StateRunning,
		}
	}

	// 4. Egress IP check (via the echo service)
	// Use internal/proxy/egress to detect the egress IP
	egressIP := detectEgressIP()
	result["egress_ip"] = egressIP

	// 5. TLS fingerprint: read the real config (explicitly show default when disabled, no longer faking Chrome 124)
	result["tls_fingerprint"] = a.GetTLSFingerprintStatus()

	// 6. Circuit breaker status: provider health metrics delivered by the server + real local gateway breakers.
	breakers := []map[string]any{}
	if metrics := a.GetProviderHealthMetrics(""); len(metrics) > 0 {
		for _, m := range metrics {
			if isOpen, _ := m["is_circuit_open"].(bool); isOpen {
				breakers = append(breakers, map[string]any{
					"provider_id":    m["provider_id"],
					"state":          "open",
					"cooldown_until": m["cooldown_until"],
					"last_error_at":  m["last_error_at"],
					"source":         "platform",
				})
			}
		}
	}
	if a.gatewaySvc != nil {
		for _, cb := range a.gatewaySvc.GetCircuitBreakerSnapshot() {
			breakers = append(breakers, map[string]any{
				"provider_id":    cb.ChannelID,
				"state":          cb.State,
				"cooldown_until": fmt.Sprintf("%ds", cb.CooldownSec),
				"last_error_at":  "-",
				"source":         "gateway",
			})
		}
	}
	result["circuit_breakers"] = breakers

	// 7. Automatic health check: returns the channel probe state held by the health checker (consecutive failures / latest result / latest check time).
	healthChecks := []map[string]any{}
	if a.gatewaySvc != nil {
		for _, h := range a.gatewaySvc.GetHealthSnapshot() {
			healthChecks = append(healthChecks, map[string]any{
				"channel_id":           h.ChannelID,
				"consecutive_failures": h.ConsecutiveFailures,
				"last_result":          h.LastResult,
				"last_check":           h.LastCheck.Format(time.RFC3339),
			})
		}
	}
	result["health_checks"] = healthChecks

	return result
}

// detectEgressIP detects the egress IP via the echo service.
func detectEgressIP() string {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://api.ipify.org?format=text")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(body))
}

func (a *App) GetSyncConfig() sync.SyncConfig {
	return a.syncMgr.GetConfig()
}

func (a *App) UpdateSyncConfig(config sync.SyncConfig) {
	a.syncMgr.UpdateConfig(config)
}

func (a *App) SyncPush() error {
	homeDir, _ := os.UserHomeDir()
	localDir := filepath.Join(homeDir, ".seasagi")
	return a.syncMgr.Push(localDir)
}

func (a *App) SyncPull() error {
	homeDir, _ := os.UserHomeDir()
	localDir := filepath.Join(homeDir, ".seasagi")
	return a.syncMgr.Pull(localDir)
}

func (a *App) GetSyncStatus() sync.SyncStatus {
	return a.syncMgr.GetStatus()
}

func (a *App) ListSessions(app string, limit int) ([]sessions.Session, error) {
	return a.sessionsSvc.ListSessions(app, limit)
}

func (a *App) GetSession(app, sessionID string) (*sessions.Session, error) {
	return a.sessionsSvc.GetSession(app, sessionID)
}

func (a *App) GetSessionMessages(app, sessionID string) ([]sessions.Message, error) {
	return a.sessionsSvc.GetMessages(app, sessionID)
}

func (a *App) SearchSessions(app, query string, limit int) ([]sessions.Session, error) {
	return a.sessionsSvc.SearchSessions(app, query, limit)
}

func (a *App) DeleteSession(app, sessionID string) error {
	return a.sessionsSvc.DeleteSession(app, sessionID)
}

// RunDoctor runs the config/security self-audit (internal/doctor): key
// storage, keychain directory permissions, MITM CA state, plaintext
// secrets in the request log, and takeover reversibility. Facts are
// collected from the real installation; the checks themselves are pure.
func (a *App) RunDoctor() doctor.Report {
	var facts doctor.Facts

	// Key storage facts (path rule mirrors internal/keychain's root:
	// $SEASAGI_KEYCHAIN_DIR or ~/.seasagi/keychain).
	keychainRoot := os.Getenv("SEASAGI_KEYCHAIN_DIR")
	if keychainRoot == "" {
		if home, err := os.UserHomeDir(); err == nil {
			keychainRoot = filepath.Join(home, ".seasagi", "keychain")
		}
	}
	if keychainRoot != "" {
		if info, err := os.Stat(keychainRoot); err == nil && info.IsDir() {
			mode := info.Mode()
			facts.KeychainDirMode = &mode
		}
		if info, err := os.Stat(filepath.Join(keychainRoot, "master.key")); err == nil {
			facts.MasterKeyExists = true
			facts.MasterKeyMode = info.Mode()
		}
	}

	// MITM CA facts.
	if a.mitmMgr != nil {
		status := a.mitmMgr.GetStatus()
		facts.CAInstalled = status.CAInstalled
		facts.CATrusted = status.CATrusted
	}

	// Plaintext secrets in the persisted request log (post-#10 redaction
	// this should always be zero; the doctor verifies that claim).
	if a.logSvc != nil {
		if entries, err := os.ReadDir(a.logSvc.Dir()); err == nil {
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || !(strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".log")) {
					continue
				}
				if n, err := doctor.ScanFileForSecrets(filepath.Join(a.logSvc.Dir(), name), 8<<20); err == nil && n > 0 {
					facts.LogSecretFindings = append(facts.LogSecretFindings, fmt.Sprintf("%s (%d)", name, n))
				}
			}
		}
	}

	// Takeover reversibility facts.
	if statuses, err := toolsetup.InspectAll(a.codingToolOptions()); err == nil {
		for _, st := range statuses {
			if st.Connected {
				facts.TakeoverConnected++
			}
			if st.Drifted {
				facts.TakeoverDrifted++
			}
		}
	}

	return doctor.Run(facts)
}

// --- Project fact base (session sedimentation, narrow version) ---

var (
	factStore    *factbase.Store
	factStoreSet atomic.Bool
)

// factbaseStore lazily opens ~/.seasagi/factbase.json.
func (a *App) factbaseStore() *factbase.Store {
	if factStoreSet.CompareAndSwap(false, true) {
		path := ""
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, ".seasagi", "factbase.json")
		}
		factStore = factbase.NewStore(path)
		_ = factStore.Load()
	}
	return factStore
}

// RebuildProjectFacts distils facts from the coding tool's recent
// sessions into the project fact base and persists it. Project key:
// for Claude Code the per-project session directory; for other tools
// the tool name (their session stores are flat).
func (a *App) RebuildProjectFacts(app string) map[string]any {
	store := a.factbaseStore()
	list, err := a.sessionsSvc.ListSessions(app, 50)
	if err != nil {
		return map[string]any{"projects": store.Projects(), "error": err.Error()}
	}
	for _, sess := range list {
		msgs, err := a.sessionsSvc.GetMessages(app, sess.ID)
		if err != nil || len(msgs) == 0 {
			continue
		}
		project := app
		if app == "claude" && sess.Path != "" {
			project = filepath.Base(filepath.Dir(sess.Path))
		}
		store.Merge(factbase.Extract(project, sess.ID, msgs))
	}
	_ = store.Save()
	return map[string]any{"projects": store.Projects()}
}

// GetProjectFacts returns the visible facts for one project.
func (a *App) GetProjectFacts(project string) []factbase.Fact {
	return a.factbaseStore().List(project)
}

// GetFactProjects lists projects present in the fact base.
func (a *App) GetFactProjects() []string {
	return a.factbaseStore().Projects()
}
