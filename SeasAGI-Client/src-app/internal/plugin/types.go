package plugin

// HookEvent is a hook event type.
type HookEvent string

const (
	HookOnRequest       HookEvent = "onRequest"
	HookOnResponse      HookEvent = "onResponse"
	HookOnError         HookEvent = "onError"
	HookOnModelSelect   HookEvent = "onModelSelect"
	HookOnComboResolve  HookEvent = "onComboResolve"
	HookOnRateLimit     HookEvent = "onRateLimit"
	HookOnQuotaExhaust  HookEvent = "onQuotaExhaust"
	HookOnProviderError HookEvent = "onProviderError"
	HookOnStreamStart   HookEvent = "onStreamStart"
	HookOnStreamEnd     HookEvent = "onStreamEnd"
	HookOnInstall       HookEvent = "onInstall"
	HookOnActivate      HookEvent = "onActivate"
	HookOnDeactivate    HookEvent = "onDeactivate"
	HookOnUninstall     HookEvent = "onUninstall"
)

// BuiltinEvents is the list of built-in events (14).
var BuiltinEvents = []HookEvent{
	HookOnRequest,
	HookOnResponse,
	HookOnError,
	HookOnModelSelect,
	HookOnComboResolve,
	HookOnRateLimit,
	HookOnQuotaExhaust,
	HookOnProviderError,
	HookOnStreamStart,
	HookOnStreamEnd,
	HookOnInstall,
	HookOnActivate,
	HookOnDeactivate,
	HookOnUninstall,
}

// PluginContext is the plugin context (passed to hook handlers).
type PluginContext struct {
	RequestID  string
	Body       interface{}
	Model      string
	Provider   string
	APIKeyInfo interface{}
	Metadata   map[string]interface{}
}

// BlockingResult is the return value of a blocking hook.
type BlockingResult struct {
	Blocked  bool
	Response interface{}
	Body     interface{}
	Metadata map[string]interface{}
}

// HookHandler is the hook handler function type.
type HookHandler func(ctx *PluginContext) *BlockingResult

// Plugin is the plugin interface.
type Plugin struct {
	Name     string
	Priority int
	Enabled  bool

	OnRequest       HookHandler
	OnResponse      HookHandler
	OnError         HookHandler
	OnModelSelect   HookHandler
	OnComboResolve  HookHandler
	OnRateLimit     HookHandler
	OnQuotaExhaust  HookHandler
	OnProviderError HookHandler
	OnStreamStart   HookHandler
	OnStreamEnd     HookHandler
	OnInstall       HookHandler
	OnActivate      HookHandler
	OnDeactivate    HookHandler
	OnUninstall     HookHandler
}

// HookRegistration is a hook registration record.
type HookRegistration struct {
	PluginName string
	Handler    HookHandler
	Priority   int
}
