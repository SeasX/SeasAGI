// Package builtins registers SeasAGI's built-in plugins into the plugin
// registry at startup. Every plug-in here is a thin adapter over an existing
// subsystem (request logs, redaction, the gateway rate limiter, 429
// failover, session stickiness, RTK/Caveman stages, the monthly cost limit)
// — no plugin invents new gateway behavior. Two mechanisms are used:
//
//   - Hook handlers: the plugin reacts at the hook points the gateway emits
//     (audit stamping, secret detection, budget checks, webhook posts).
//   - Gateway gates: for behavior that lives inside the forwarding path
//     (failover, stickiness, per-channel rate limiting, RTK/Caveman), the
//     gateway consults Registry.IsEnabled at the decision point, so the
//     Plugin Management switch genuinely controls the behavior.
//
// Enable state resolution at registration: the persisted plugin_enabled
// map wins; context-compact / output-trim fall back to the RTK / Caveman
// config fields (their execution state); everything else falls back to
// the catalog default below.
package builtins

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// Info describes one built-in plugin for the Plugin Management page.
type Info struct {
	Name           string
	DefaultEnabled bool
	// ConfigKind names the config editor the page renders inside the
	// plugin's card: "" (none), "rate-limit", "rtk", "caveman",
	// "budget", "sticky", "webhook".
	ConfigKind string
	// Hooks lists the hook events the plugin's behavior hangs off
	// (gateway gates included), shown on the card.
	Hooks []string
}

// Catalog returns the built-in plugin catalog in display order.
func Catalog() []Info {
	return []Info{
		{Name: plugin.NameRequestAudit, DefaultEnabled: true, Hooks: []string{"onResponse", "onStreamEnd", "onError"}},
		{Name: plugin.NameRedactGuard, DefaultEnabled: true, Hooks: []string{"onRequest"}},
		{Name: plugin.NameRateLimit, DefaultEnabled: true, ConfigKind: "rate-limit", Hooks: []string{"onRequest"}},
		{Name: plugin.NameFailover429, DefaultEnabled: true, Hooks: []string{"onRateLimit", "onProviderError"}},
		{Name: plugin.NameQuotaWatch, DefaultEnabled: true, Hooks: []string{"onQuotaExhaust"}},
		{Name: plugin.NameCostAttribution, DefaultEnabled: true, Hooks: []string{"onResponse", "onStreamEnd"}},
		{Name: plugin.NameSessionSticky, DefaultEnabled: true, ConfigKind: "sticky", Hooks: []string{"onModelSelect", "onComboResolve"}},
		{Name: plugin.NameContextCompact, DefaultEnabled: false, ConfigKind: "rtk", Hooks: []string{"onRequest"}},
		{Name: plugin.NameOutputTrim, DefaultEnabled: false, ConfigKind: "caveman", Hooks: []string{"onRequest"}},
		{Name: plugin.NameBudgetGuard, DefaultEnabled: false, ConfigKind: "budget", Hooks: []string{"onRequest"}},
		{Name: plugin.NameWebhookNotify, DefaultEnabled: false, ConfigKind: "webhook", Hooks: []string{"onError", "onQuotaExhaust"}},
	}
}

// Deps are the subsystems the built-in plugins adapt.
type Deps struct {
	Config *config.Service
	Usage  *usage.Service
	// HTTPClient posts webhooks; nil uses a default 3s-timeout client.
	HTTPClient *http.Client
}

// RegisterAll registers every built-in plugin into reg. Safe to call once
// at App startup; plugins whose deps are missing degrade to inert
// handlers rather than failing registration.
func RegisterAll(reg *plugin.Registry, deps Deps) {
	if reg == nil {
		return
	}
	cfg := config.AppConfig{}
	if deps.Config != nil {
		cfg = deps.Config.GetConfig()
	}
	enabled := func(info Info) bool {
		if v, ok := cfg.PluginEnabled[info.Name]; ok {
			return v
		}
		switch info.Name {
		case plugin.NameContextCompact:
			return cfg.RTKEnabled
		case plugin.NameOutputTrim:
			return cfg.CavemanEnabled
		}
		return info.DefaultEnabled
	}
	catalogByName := make(map[string]Info, len(Catalog()))
	for _, info := range Catalog() {
		catalogByName[info.Name] = info
	}
	mk := func(p *plugin.Plugin) {
		p.Enabled = enabled(catalogByName[p.Name])
		reg.Register(p)
	}

	// request-audit: stamp every finished request into the plugin audit
	// trail. The durable full record stays the request log; this is the
	// rolling window the Plugin Management page shows.
	audit := func(action string) plugin.HookHandler {
		return func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			reg.AddAudit(plugin.NameRequestAudit, action)
			return nil
		}
	}
	mk(&plugin.Plugin{Name: plugin.NameRequestAudit,
		Priority:    90,
		OnResponse:  audit("request_completed"),
		OnStreamEnd: audit("request_completed"),
		OnError:     audit("request_failed"),
	})

	// redact-guard: scan the outgoing request body for plaintext secrets
	// and record a detection event. Warn-only by design (redact-first is
	// the log path's job; blocking here would break legitimate prompts
	// that merely mention a key). The secret value is never recorded.
	mk(&plugin.Plugin{Name: plugin.NameRedactGuard,
		Priority: 10,
		OnRequest: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			if ctx == nil || ctx.Body == nil {
				return nil
			}
			raw, err := json.Marshal(ctx.Body)
			if err != nil {
				return nil
			}
			if logging.RedactText(string(raw)) != string(raw) {
				reg.AddAudit(plugin.NameRedactGuard, "secret_detected_in_request")
				if ctx.Metadata != nil {
					ctx.Metadata["redact_guard"] = "secret_detected"
				}
				return &plugin.BlockingResult{Metadata: ctx.Metadata}
			}
			return nil
		},
	})

	// rate-limit: the switch gates the gateway's per-channel limiter
	// (gateway consults IsEnabled in checkChannelRateLimit). No handler:
	// the limiter itself lives in the gateway, this plugin is its face.
	mk(&plugin.Plugin{Name: plugin.NameRateLimit, Priority: 20})

	// failover-429: the switch gates 429 failover inside forwardPass;
	// the handler records each upstream 429 the gateway reports.
	mk(&plugin.Plugin{Name: plugin.NameFailover429,
		Priority: 30,
		OnRateLimit: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			reg.AddAudit(plugin.NameFailover429, "upstream_429")
			return nil
		},
		OnProviderError: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			reg.AddAudit(plugin.NameFailover429, "provider_error")
			return nil
		},
	})

	// quota-watch: quota exhaustion becomes a visible audit event
	// instead of a silent failure.
	mk(&plugin.Plugin{Name: plugin.NameQuotaWatch,
		Priority: 40,
		OnQuotaExhaust: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			reg.AddAudit(plugin.NameQuotaWatch, "quota_exhausted")
			return nil
		},
	})

	// cost-attribution: stamp completed requests with the configured
	// project / cost-center attribution into the audit trail. The usage
	// accounting itself stays in the gateway's usage recording.
	mk(&plugin.Plugin{Name: plugin.NameCostAttribution,
		Priority: 95,
		OnResponse: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			action := "cost_attributed"
			if deps.Config != nil {
				if attr := deps.Config.GetAttribution(); attr.DefaultProjectID != "" {
					action = "cost_attributed:" + attr.DefaultProjectID
				}
			}
			reg.AddAudit(plugin.NameCostAttribution, action)
			return nil
		},
	})

	// session-sticky: the switch gates session reordering inside
	// orderCandidates. No handler; the config editor adjusts
	// StickyChannelUse through the existing routing settings.
	mk(&plugin.Plugin{Name: plugin.NameSessionSticky, Priority: 50})

	// context-compact (RTK) and output-trim (Caveman): execution lives
	// in the gateway's request stages, gated by IsEnabled there and
	// mirrored into the RTK/Caveman config fields by the App toggle.
	mk(&plugin.Plugin{Name: plugin.NameContextCompact, Priority: 60})
	mk(&plugin.Plugin{Name: plugin.NameOutputTrim, Priority: 61})

	// budget-guard: warn (audit) once the monthly cost reaches the
	// configured limit; block only when budget_guard_block is set.
	mk(&plugin.Plugin{Name: plugin.NameBudgetGuard,
		Priority: 15,
		OnRequest: func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			if deps.Config == nil || deps.Usage == nil {
				return nil
			}
			limit := deps.Config.GetRateLimitConfig().MonthlyCostLimitUSD
			if limit <= 0 {
				return nil
			}
			if deps.Usage.GetUsageSummary().MonthCostUSD < limit {
				return nil
			}
			reg.AddAudit(plugin.NameBudgetGuard, "budget_limit_reached")
			if !deps.Config.GetConfig().BudgetGuardBlock {
				return nil
			}
			return &plugin.BlockingResult{
				Blocked: true,
				Response: map[string]any{
					"error": map[string]any{
						"message": "monthly budget limit reached (budget-guard plugin)",
						"type":    "budget_guard_blocked",
						"code":    "budget_guard_blocked",
					},
				},
			}
		},
	})

	// webhook-notify: POST request failures and quota exhaustion to the
	// configured webhook, fire-and-forget. Inert without a URL.
	client := deps.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	notify := func(event string) plugin.HookHandler {
		return func(ctx *plugin.PluginContext) *plugin.BlockingResult {
			if deps.Config == nil {
				return nil
			}
			target := strings.TrimSpace(deps.Config.GetConfig().WebhookNotifyURL)
			if target == "" {
				return nil
			}
			payload, _ := json.Marshal(map[string]any{
				"event":     event,
				"model":     ctxModel(ctx),
				"provider":  ctxProvider(ctx),
				"timestamp": time.Now().UTC().Format(time.RFC3339),
			})
			go func() {
				resp, err := client.Post(target, "application/json", bytes.NewReader(payload))
				if err != nil {
					reg.AddAudit(plugin.NameWebhookNotify, "webhook_failed")
					return
				}
				_ = resp.Body.Close()
				reg.AddAudit(plugin.NameWebhookNotify, "webhook_sent")
			}()
			return nil
		}
	}
	mk(&plugin.Plugin{Name: plugin.NameWebhookNotify,
		Priority:       99,
		OnError:        notify("request_failed"),
		OnQuotaExhaust: notify("quota_exhausted"),
	})
}

func ctxModel(ctx *plugin.PluginContext) string {
	if ctx == nil {
		return ""
	}
	return ctx.Model
}

func ctxProvider(ctx *plugin.PluginContext) string {
	if ctx == nil {
		return ""
	}
	return ctx.Provider
}
