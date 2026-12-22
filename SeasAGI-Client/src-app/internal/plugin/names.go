package plugin

// Built-in plugin names. These are the stable identifiers used by the
// gateway gates, the persisted plugin_enabled config map, the MCP
// list_plugins tool and the Plugin Management page — never rename one
// once shipped, or saved user preferences would silently detach.
const (
	NameRequestAudit    = "request-audit"
	NameRedactGuard     = "redact-guard"
	NameRateLimit       = "rate-limit"
	NameFailover429     = "failover-429"
	NameQuotaWatch      = "quota-watch"
	NameCostAttribution = "cost-attribution"
	NameSessionSticky   = "session-sticky"
	NameContextCompact  = "context-compact"
	NameOutputTrim      = "output-trim"
	NameBudgetGuard     = "budget-guard"
	NameWebhookNotify   = "webhook-notify"
)
