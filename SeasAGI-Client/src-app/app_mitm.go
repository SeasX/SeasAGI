package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
	"github.com/SeasAGI/SeasAGI-Client/internal/network"
)

// TestMITMDomain tests connectivity of the given domain through the MITM proxy.
// Returns status code, latency (ms), whether it was intercepted, and error info.
func (a *App) TestMITMDomain(domain string) map[string]any {
	result := map[string]any{
		"domain":      domain,
		"reachable":   false,
		"intercepted": false,
		"status_code": 0,
		"latency_ms":  0,
		"error":       "",
	}

	if a.mitmMgr == nil {
		result["error"] = "MITM manager not initialized"
		return result
	}

	status := a.mitmMgr.GetStatus()
	if status.State != mitm.StateRunning {
		result["error"] = "MITM proxy not running"
		return result
	}

	// Check whether the domain is in the interception rules
	intercepted := a.mitmMgr.GetRules()
	isIntercepted := false
	for _, d := range intercepted {
		if d == domain {
			isIntercepted = true
			break
		}
	}
	result["intercepted"] = isIntercepted

	// Send an HTTPS request through the local proxy to test connectivity
	// Validate TLS with the MITM CA cert pool to avoid "tls: failed to verify certificate" errors
	proxyURL, _ := neturl.Parse(fmt.Sprintf("http://127.0.0.1:%d", status.ProxyPort))

	tlsConfig := &tls.Config{}
	if caPool := a.mitmMgr.CertPool(); caPool != nil {
		tlsConfig.RootCAs = caPool
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: tlsConfig,
		},
	}

	targetURL := fmt.Sprintf("https://%s/", domain)
	start := time.Now()
	resp, err := client.Get(targetURL)
	latency := time.Since(start).Milliseconds()
	result["latency_ms"] = latency

	if err != nil {
		result["error"] = err.Error()
		return result
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	result["reachable"] = true
	result["status_code"] = resp.StatusCode
	return result
}

// GetMITMEnvHint returns the proxy environment variable set/unset commands for the current shell.
func (a *App) GetMITMEnvHint() map[string]string {
	if a.mitmMgr == nil {
		return nil
	}
	port := a.mitmMgr.GetStatus().ProxyPort
	if port == 0 {
		port = 8080
	}
	proxyAddr := fmt.Sprintf("http://127.0.0.1:%d", port)
	hint := mitm.DetectShellEnv(proxyAddr)
	return map[string]string{
		"shell":       hint.Shell,
		"export_cmds": hint.ExportCmds,
		"unset_cmds":  hint.UnsetCmds,
	}
}

// === UI-Batch 5: MITM Target + Notion/Obsidian ===

// GetMITMTargets returns all MITM target presets (including dynamically fetched enterprise targets).
func (a *App) GetMITMTargets() []map[string]any {
	targets := mitm.MergedTargets()
	result := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		hosts := make([]string, 0, len(t.Hosts))
		hosts = append(hosts, t.Hosts...)
		models := make([]map[string]any, 0, len(t.DefaultModels))
		for _, m := range t.DefaultModels {
			models = append(models, map[string]any{"id": m.ID, "name": m.Name})
		}
		endpoints := make([]string, 0, len(t.EndpointPatterns))
		endpoints = append(endpoints, t.EndpointPatterns...)
		result = append(result, map[string]any{
			"id":                t.ID,
			"name":              t.Name,
			"icon":              t.Icon,
			"color":             t.Color,
			"hosts":             hosts,
			"port":              t.Port,
			"endpoint_patterns": endpoints,
			"default_models":    models,
			"viability":         t.Viability,
		})
	}
	return result
}

// FetchMITMTargetsFromEnterprise dynamically pulls the MITM target list from the enterprise server.
// On success it is merged with the local presets (enterprise preferred), so later GetMITMTargets calls return the merged result.
func (a *App) FetchMITMTargetsFromEnterprise() map[string]any {
	token := ""
	if a.authSvc.IsLoggedIn() {
		token = a.authSvc.GetPlatformToken()
	}
	if err := mitm.FetchTargetsFromEnterprise(a.ctx, token); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true}
}

// GetMITMRoutingConfig returns the routing map configuration for MITM-intercepted requests.
func (a *App) GetMITMRoutingConfig() map[string]any {
	cfg := a.configSvc.GetMITMRoutingConfig()
	rules := make([]map[string]any, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		rules = append(rules, map[string]any{
			"id":            r.ID,
			"enabled":       r.Enabled,
			"priority":      r.Priority,
			"target_id":     r.TargetID,
			"endpoint_path": r.EndpointPath,
			"request_model": r.RequestModel,
			"action":        r.Action,
			"combo_name":    r.ComboName,
			"model":         r.Model,
			"constraints":   r.Constraints,
			"source":        r.Source,
		})
	}
	return map[string]any{
		"enabled":            cfg.Enabled,
		"default_action":     cfg.DefaultAction,
		"default_combo_name": cfg.DefaultCombo,
		"default_model":      cfg.DefaultModel,
		"security_mode":      cfg.SecurityMode,
		"rules":              rules,
	}
}

// GetMITMEnterpriseRules returns the MITM routing rules delivered by the enterprise (read-only, pinned at the bottom).
func (a *App) GetMITMEnterpriseRules() []map[string]any {
	entRules := mitm.EnterpriseRoutingRules()
	rules := make([]map[string]any, 0, len(entRules))
	for _, r := range entRules {
		rules = append(rules, map[string]any{
			"id":            r.ID,
			"enabled":       r.Enabled,
			"priority":      r.Priority,
			"target_id":     r.TargetID,
			"endpoint_path": r.EndpointPath,
			"request_model": r.RequestModel,
			"action":        r.Action,
			"combo_name":    r.ComboName,
			"model":         r.Model,
			"constraints":   r.Constraints,
			"source":        r.Source,
		})
	}
	return rules
}

// FetchMITMRoutingFromEnterprise pulls the default MITM routing rules from the enterprise server (same style as FetchMITMTargetsFromEnterprise).
func (a *App) FetchMITMRoutingFromEnterprise() map[string]any {
	token := ""
	if a.authSvc.IsLoggedIn() {
		token = a.authSvc.GetPlatformToken()
	}
	if err := mitm.FetchRoutingRulesFromEnterprise(a.ctx, token); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "count": len(mitm.EnterpriseRoutingRules())}
}

// SetMITMRoutingConfig sets the routing map configuration for MITM-intercepted requests (returns an error on validation failure, nothing is persisted).
func (a *App) SetMITMRoutingConfig(cfg map[string]any) error {
	parsed := config.MITMRoutingConfig{}
	if v, ok := cfg["enabled"]; ok {
		parsed.Enabled, _ = v.(bool)
	}
	if v, ok := cfg["default_action"].(string); ok {
		parsed.DefaultAction = v
	}
	if v, ok := cfg["default_combo_name"].(string); ok {
		parsed.DefaultCombo = v
	}
	if v, ok := cfg["default_model"].(string); ok {
		parsed.DefaultModel = v
	}
	if v, ok := cfg["security_mode"].(string); ok {
		parsed.SecurityMode = v
	}
	if raw, ok := cfg["rules"].([]any); ok {
		parsed.Rules = make([]config.MITMRoutingRule, 0, len(raw))
		for _, item := range raw {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rule := config.MITMRoutingRule{}
			if v, ok := m["id"].(string); ok {
				rule.ID = v
			}
			if v, ok := m["enabled"].(bool); ok {
				rule.Enabled = v
			}
			if v, ok := m["priority"]; ok {
				rule.Priority, _ = toInt(v)
			}
			if v, ok := m["target_id"].(string); ok {
				rule.TargetID = v
			}
			if v, ok := m["endpoint_path"].(string); ok {
				rule.EndpointPath = v
			}
			if v, ok := m["request_model"].(string); ok {
				rule.RequestModel = v
			}
			if v, ok := m["action"].(string); ok {
				rule.Action = v
			}
			if v, ok := m["combo_name"].(string); ok {
				rule.ComboName = v
			}
			if v, ok := m["model"].(string); ok {
				rule.Model = v
			}
			if v, ok := m["constraints"].(map[string]any); ok {
				rule.Constraints = v
			}
			parsed.Rules = append(parsed.Rules, rule)
		}
	}
	return a.configSvc.SetMITMRoutingConfig(parsed)
}

// SetMITMManager injects the MITM Manager instance.
func (a *App) SetMITMManager(mgr *mitm.Manager) {
	a.mitmMgr = mgr
}

// StartMITM starts the MITM transparent proxy.
func (a *App) StartMITM() error {
	if a.mitmMgr == nil {
		return fmt.Errorf("MITM manager not initialized")
	}
	return a.mitmMgr.Start(a.ctx)
}

// StopMITM stops the MITM transparent proxy.
func (a *App) StopMITM() error {
	if a.mitmMgr == nil {
		return nil
	}
	return a.mitmMgr.Stop()
}

// IsMITMRunning checks whether MITM is running.
func (a *App) IsMITMRunning() bool {
	if a.mitmMgr == nil {
		return false
	}
	return a.mitmMgr.GetStatus().State == mitm.StateRunning
}

// GetMITMStatus returns the MITM running status.
func (a *App) GetMITMStatus() map[string]any {
	if a.mitmMgr == nil {
		return map[string]any{
			"state":                 "stopped",
			"error":                 "not initialized",
			"system_proxy":          false,
			"system_proxy_active":   false,
			"residual_system_proxy": false,
		}
	}
	s := a.mitmMgr.GetStatus()
	systemProxyActive := s.SystemProxy
	if setter := network.NewSystemProxySetter(); setter != nil {
		if active, err := setter.IsActive(); err == nil {
			systemProxyActive = active
		}
	}
	return map[string]any{
		"state":                 string(s.State),
		"proxy_port":            s.ProxyPort,
		"ca_installed":          s.CAInstalled,
		"ca_trusted":            s.CATrusted,
		"rules_count":           s.RulesCount,
		"system_proxy":          s.SystemProxy,
		"system_proxy_owned":    s.SystemProxyOwned,
		"system_proxy_active":   systemProxyActive,
		"residual_system_proxy": systemProxyActive && s.State != mitm.StateRunning,
		"last_error":            s.LastError,
	}
}

// GetMITMRules returns the current list of intercepted domains.
func (a *App) GetMITMRules() []string {
	if a.mitmMgr == nil {
		return []string{}
	}
	return a.mitmMgr.GetRules()
}

// AddMITMRule dynamically adds an intercepted domain.
func (a *App) AddMITMRule(domain string) error {
	if a.mitmMgr == nil {
		return fmt.Errorf("MITM manager not initialized")
	}
	return a.mitmMgr.AddRule(domain)
}

// RemoveMITMRule dynamically removes an intercepted domain.
func (a *App) RemoveMITMRule(domain string) error {
	if a.mitmMgr == nil {
		return fmt.Errorf("MITM manager not initialized")
	}
	return a.mitmMgr.RemoveRule(domain)
}

// GetMITMRecentIntercepts returns the most recent n interception log entries.
func (a *App) GetMITMRecentIntercepts(n int) []map[string]any {
	if a.mitmMgr == nil {
		return nil
	}
	entries := a.mitmMgr.GetRecentIntercepts(n)
	result := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		result = append(result, map[string]any{
			"time":        e.Time,
			"method":      e.Method,
			"host":        e.Host,
			"path":        e.Path,
			"status":      e.Status,
			"intercepted": e.Intercepted,
			"duration_ms": e.DurationMs,
		})
	}
	return result
}
