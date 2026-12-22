# SeasAGI Plugins

SeasAGI's gateway exposes a plugin system with two halves:

- **Hook plugins** react at 14 lifecycle events while requests flow through
  the local gateway: `onRequest`, `onResponse`, `onError`, `onModelSelect`,
  `onComboResolve`, `onRateLimit`, `onQuotaExhaust`, `onProviderError`,
  `onStreamStart`, `onStreamEnd`, plus the lifecycle events `onInstall`,
  `onActivate`, `onDeactivate`, `onUninstall`. `onRequest` is blocking: a
  plugin may rewrite the request body or reject the request with a custom
  response. All other runtime hooks are fire-and-forget or chained
  observers.
- **The MCP gateway** exposes the gateway itself as 20 tools (`get_health`,
  `list_plugins`, `set_budget_guard`, …) to MCP clients.

Eleven plugins ship built in and are managed — switched and configured —
on the client's **Plugin Management** page, and nowhere else:

| Plugin | Default | What it does |
|---|---|---|
| request-audit | on | Stamps every finished request into the plugin audit trail |
| redact-guard | on | Detects plaintext secrets in outgoing requests (warn only) |
| rate-limit | on | The gateway per-channel rate limiter; limits edited on its card |
| failover-429 | on | Upstream 429 fails over to the next candidate channel |
| quota-watch | on | Audit event when a channel or grant runs out of quota |
| cost-attribution | on | Stamps the configured project / cost center onto requests |
| session-sticky | on | A session stays on one channel; sticky count edited on its card |
| context-compact | off | RTK tool-result compression + session compaction budgets |
| output-trim | off | Caveman output trim (brevity instruction injection) |
| budget-guard | off | Warns at the monthly cost limit; optional blocking mode |
| webhook-notify | off | POSTs failures / quota exhaustion to a webhook URL |

## Third-party plugin packages

A plugin package is a directory containing `plugin.json`:

```json
{
  "name": "hello-audit",
  "version": "0.1.0",
  "author": "SeasAGI contributors",
  "description": "What the plugin does",
  "homepage": "https://example.com/hello-audit",
  "source": "https://github.com/you/hello-audit",
  "hooks": ["onResponse"],
  "translators": [],
  "custom_selector": false,
  "interceptors": [],
  "entry": ""
}
```

Fields follow `PluginManifest` in `SeasAGI-Client/src-app/internal/plugin/sdk.go`
(SDK version 1.0.0). A working sample lives in
`SeasAGI-Client/src-app/examples/plugins/hello-audit/`.

Packages install through the plugin store, from a GitHub repo
(`InstallFromGitHub`, which fetches `plugin.json` from the repo's default
branch) or from a local directory (`InstallFromLocal`).

### Execution model — read this before writing a plugin

Plugins execute **in-process**. There is no sandbox and no dynamic code
loading: installing a package currently registers its manifest with the
store (name, version, declared capabilities) and nothing more — a manifest
cannot bring its own executable hooks. Hook handlers are Go code compiled
into the client, exactly like the eleven built-ins (see
`internal/builtins`). Treat third-party execution as a roadmap item, not a
current capability; until it lands, the store is a registry of declared
plugins, and any plugin that must *run* has to be contributed as code.

The trust model follows from this: never install a package whose source
you have not read, and expect a future execution sandbox to be opt-in per
plugin.
