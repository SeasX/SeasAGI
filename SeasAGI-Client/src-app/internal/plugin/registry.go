package plugin

import (
	"sort"
	"sync"
	"time"
)

// maxAuditEntries limits the audit log length, avoiding unbounded growth after long-running operation.
const maxAuditEntries = 200

// AuditEntry is a plugin runtime audit entry (register, enable, disable, uninstall).
type AuditEntry struct {
	Plugin    string `json:"plugin"`
	Action    string `json:"action"`
	Timestamp string `json:"timestamp"`
}

// Registry is the plugin registry.
type Registry struct {
	mu          sync.RWMutex
	plugins     map[string]*Plugin
	hookMap     map[HookEvent][]HookRegistration
	rateLimiter *RateLimiter
	audit       []AuditEntry
}

// addAuditLocked appends an audit entry (the caller must already hold the write lock).
func (r *Registry) addAuditLocked(pluginName, action string) {
	r.audit = append(r.audit, AuditEntry{
		Plugin:    pluginName,
		Action:    action,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if len(r.audit) > maxAuditEntries {
		r.audit = append([]AuditEntry(nil), r.audit[len(r.audit)-maxAuditEntries:]...)
	}
}

// AddAudit appends a runtime audit entry (used by built-in plugins to record
// what they observed or did, e.g. request-audit logging a completed request).
// Lifecycle actions (register/enable/disable/unregister) are recorded
// internally; this is the entry point for everything else.
func (r *Registry) AddAudit(pluginName, action string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addAuditLocked(pluginName, action)
}

// GetAuditLog returns a snapshot of the audit log (in chronological order).
func (r *Registry) GetAuditLog() []AuditEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]AuditEntry, len(r.audit))
	copy(out, r.audit)
	return out
}

// NewRegistry creates a registry.
func NewRegistry() *Registry {
	return &Registry{
		plugins:     make(map[string]*Plugin),
		hookMap:     make(map[HookEvent][]HookRegistration),
		rateLimiter: NewRateLimiter(100, 1000), // 100 calls/second
	}
}

// Register registers a plugin.
func (r *Registry) Register(p *Plugin) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if p.Name == "" {
		return
	}

	r.plugins[p.Name] = p
	r.addAuditLocked(p.Name, "register")

	// Register all non-nil hooks
	if p.Enabled {
		r.registerHooksUnlocked(p)
	}
}

// registerHooksUnlocked registers all hooks of a plugin (without locking).
func (r *Registry) registerHooksUnlocked(p *Plugin) {
	hooks := r.getPluginHooks(p)
	for event, handler := range hooks {
		if handler == nil {
			continue
		}
		r.addHookUnlocked(event, p.Name, handler, p.Priority)
	}
}

// getPluginHooks returns all hooks of a plugin.
func (r *Registry) getPluginHooks(p *Plugin) map[HookEvent]HookHandler {
	return map[HookEvent]HookHandler{
		HookOnRequest:       p.OnRequest,
		HookOnResponse:      p.OnResponse,
		HookOnError:         p.OnError,
		HookOnModelSelect:   p.OnModelSelect,
		HookOnComboResolve:  p.OnComboResolve,
		HookOnRateLimit:     p.OnRateLimit,
		HookOnQuotaExhaust:  p.OnQuotaExhaust,
		HookOnProviderError: p.OnProviderError,
		HookOnStreamStart:   p.OnStreamStart,
		HookOnStreamEnd:     p.OnStreamEnd,
		HookOnInstall:       p.OnInstall,
		HookOnActivate:      p.OnActivate,
		HookOnDeactivate:    p.OnDeactivate,
		HookOnUninstall:     p.OnUninstall,
	}
}

// addHookUnlocked adds a hook registration (without locking).
func (r *Registry) addHookUnlocked(event HookEvent, pluginName string, handler HookHandler, priority int) {
	list, ok := r.hookMap[event]
	if !ok {
		list = []HookRegistration{}
	}

	// Prevent duplicate registration
	for _, reg := range list {
		if reg.PluginName == pluginName {
			return
		}
	}

	list = append(list, HookRegistration{
		PluginName: pluginName,
		Handler:    handler,
		Priority:   priority,
	})

	// Sort by priority ascending (lower values execute first)
	sort.Slice(list, func(i, j int) bool {
		return list[i].Priority < list[j].Priority
	})

	r.hookMap[event] = list
}

// Unregister unregisters a plugin.
func (r *Registry) Unregister(pluginName string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.plugins, pluginName)
	r.addAuditLocked(pluginName, "unregister")

	// Remove from all hook lists
	for event, list := range r.hookMap {
		filtered := make([]HookRegistration, 0, len(list))
		for _, reg := range list {
			if reg.PluginName != pluginName {
				filtered = append(filtered, reg)
			}
		}
		r.hookMap[event] = filtered
	}

	// Clear the rate limit state
	r.rateLimiter.Reset(pluginName)
}

// Enable enables a plugin.
func (r *Registry) Enable(pluginName string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	p, ok := r.plugins[pluginName]
	if !ok {
		return false
	}

	p.Enabled = true
	r.registerHooksUnlocked(p)
	r.addAuditLocked(pluginName, "enable")
	return true
}

// Disable disables a plugin.
func (r *Registry) Disable(pluginName string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	p, ok := r.plugins[pluginName]
	if !ok {
		return false
	}

	p.Enabled = false
	r.addAuditLocked(pluginName, "disable")

	// Remove from all hook lists
	for event, list := range r.hookMap {
		filtered := make([]HookRegistration, 0, len(list))
		for _, reg := range list {
			if reg.PluginName != pluginName {
				filtered = append(filtered, reg)
			}
		}
		r.hookMap[event] = filtered
	}

	return true
}

// IsEnabled checks whether a plugin is enabled.
func (r *Registry) IsEnabled(pluginName string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.plugins[pluginName]
	if !ok {
		return false
	}
	return p.Enabled
}

// GetPlugin returns a plugin.
func (r *Registry) GetPlugin(pluginName string) *Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.plugins[pluginName]
}

// ListPlugins lists all plugins.
func (r *Registry) ListPlugins() []*Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]*Plugin, 0, len(r.plugins))
	for _, p := range r.plugins {
		result = append(result, p)
	}
	return result
}

// GetHooks returns all hooks for an event (sorted by priority).
func (r *Registry) GetHooks(event HookEvent) []HookRegistration {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.hookMap[event]
}

// GetActiveEvents returns the events that have registered handlers.
func (r *Registry) GetActiveEvents() []HookEvent {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var events []HookEvent
	for event, list := range r.hookMap {
		if len(list) > 0 {
			events = append(events, event)
		}
	}
	return events
}

// Reset clears all registrations (used for testing).
func (r *Registry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.plugins = make(map[string]*Plugin)
	r.hookMap = make(map[HookEvent][]HookRegistration)
	r.rateLimiter.ResetAll()
}
