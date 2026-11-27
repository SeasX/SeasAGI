package mcp

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// MAG-11: MCP router and tool governance.
//
// ToolCatalog is the single entry point for discovered upstream tools.
// Router adds capability negotiation, a static whitelist and per-tool execution
// statistics on top of it. Cost accounting is intentionally out of scope here.

var (
	// ErrCapabilityUnsupported is returned when a client without dynamic
	// discovery capability tries to find or call tools.
	ErrCapabilityUnsupported = errors.New("mcp: client capability not supported")
	// ErrToolNotAllowed is returned when a tool is not in the static whitelist
	// or is rejected by the authorization predicate.
	ErrToolNotAllowed = errors.New("mcp: tool not allowed")
)

// ToolKey uniquely identifies a tool exposed by an upstream server.
type ToolKey struct {
	Server string
	Tool   string
}

// CatalogEntry is a tool together with the server that exposes it.
type CatalogEntry struct {
	Server string       `json:"server"`
	Tool   UpstreamTool `json:"tool"`
}

// ToolCatalog aggregates tools from multiple upstream servers with deduplication.
type ToolCatalog struct {
	mu    sync.RWMutex
	tools map[string]map[string]UpstreamTool
}

// NewToolCatalog creates an empty tool catalog.
func NewToolCatalog() *ToolCatalog {
	return &ToolCatalog{tools: make(map[string]map[string]UpstreamTool)}
}

// Register adds a tool under server. Duplicates (same server and tool name) are
// ignored and reported via the returned bool. Registration keeps the first tool.
func (c *ToolCatalog) Register(server string, tool UpstreamTool) bool {
	if server == "" || tool.Name == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	byTool, ok := c.tools[server]
	if !ok {
		byTool = make(map[string]UpstreamTool)
		c.tools[server] = byTool
	}
	if _, exists := byTool[tool.Name]; exists {
		return false
	}
	byTool[tool.Name] = tool
	return true
}

// List returns all catalog entries sorted by server then tool name.
func (c *ToolCatalog) List() []CatalogEntry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entries := make([]CatalogEntry, 0)
	for server, byTool := range c.tools {
		for _, tool := range byTool {
			entries = append(entries, CatalogEntry{Server: server, Tool: tool})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Server != entries[j].Server {
			return entries[i].Server < entries[j].Server
		}
		return entries[i].Tool.Name < entries[j].Tool.Name
	})
	return entries
}

// Find returns entries matching the given server name, tool name or the
// namespaced form "server__tool". An empty query returns no entries.
func (c *ToolCatalog) Find(serverOrTool string) []CatalogEntry {
	if serverOrTool == "" {
		return nil
	}
	var matched []CatalogEntry
	for _, entry := range c.List() {
		if entry.Server == serverOrTool ||
			entry.Tool.Name == serverOrTool ||
			namespace(entry.Server, entry.Tool.Name) == serverOrTool {
			matched = append(matched, entry)
		}
	}
	return matched
}

// ClientCapabilities describes what an MCP client supports.
type ClientCapabilities struct {
	DynamicDiscovery bool `json:"dynamic_discovery"`
}

// CapabilityNegotiator decides which capabilities are available for a client.
type CapabilityNegotiator struct {
	caps ClientCapabilities
}

// NewCapabilityNegotiator creates a negotiator for the given client capabilities.
func NewCapabilityNegotiator(caps ClientCapabilities) *CapabilityNegotiator {
	return &CapabilityNegotiator{caps: caps}
}

// Supported reports whether the client supports dynamic tool discovery.
func (n *CapabilityNegotiator) Supported() bool {
	return n.caps.DynamicDiscovery
}

// DynamicDiscovery is an alias of Supported.
func (n *CapabilityNegotiator) DynamicDiscovery() bool {
	return n.Supported()
}

// ToolStats accumulates per-tool execution statistics.
type ToolStats struct {
	Calls      int   `json:"calls"`
	DurationMs int64 `json:"duration_ms"`
	Errors     int   `json:"errors"`
	Retries    int   `json:"retries"`
}

// ToolUsageRecorder receives one notification per completed tool call so the
// caller can fold tool usage into a unified usage stream (MAG-11). It is a plain
// callback rather than a direct dependency on internal/usage, keeping the router
// free of an import cycle.
type ToolUsageRecorder func(server, tool string, durationMs int64, isError bool)

// Router governs tool discovery and execution on top of a ToolCatalog.
type Router struct {
	catalog    *ToolCatalog
	negotiator *CapabilityNegotiator

	mu        sync.RWMutex
	whitelist map[string]map[string]struct{}
	// whitelistEnabled is false until a whitelist is configured, preserving the
	// legacy "all tools allowed" behavior for existing callers.
	whitelistEnabled bool
	stats            map[ToolKey]*ToolStats
	// usageRecorder is optional; when set it is notified after each CallTool.
	usageRecorder ToolUsageRecorder
}

// NewRouter creates a router. Nil catalog/negotiator fall back to empty defaults.
func NewRouter(catalog *ToolCatalog, negotiator *CapabilityNegotiator) *Router {
	if catalog == nil {
		catalog = NewToolCatalog()
	}
	if negotiator == nil {
		negotiator = NewCapabilityNegotiator(ClientCapabilities{})
	}
	return &Router{
		catalog:    catalog,
		negotiator: negotiator,
		whitelist:  make(map[string]map[string]struct{}),
		stats:      make(map[ToolKey]*ToolStats),
	}
}

// Catalog exposes the underlying tool catalog.
func (r *Router) Catalog() *ToolCatalog {
	return r.catalog
}

// SetCapabilities updates the client capabilities used for capability
// negotiation. It lets a caller enable the router's discovery path only when the
// client declares support, keeping the legacy path when it does not.
func (r *Router) SetCapabilities(caps ClientCapabilities) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.negotiator = NewCapabilityNegotiator(caps)
}

// capabilitySupported reports whether the client supports dynamic discovery.
func (r *Router) capabilitySupported() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.negotiator != nil && r.negotiator.Supported()
}

// FindTools looks up tools but requires the client to support dynamic discovery.
func (r *Router) FindTools(serverOrTool string) ([]CatalogEntry, error) {
	if !r.capabilitySupported() {
		return nil, fmt.Errorf("%w: client does not support dynamic tool discovery", ErrCapabilityUnsupported)
	}
	return r.catalog.Find(serverOrTool), nil
}

// SetWhitelist records the allowed tools for a server and enables whitelist
// enforcement. Once configured, any tool not listed is denied by IsAllowed.
func (r *Router) SetWhitelist(server string, tools []string) {
	set := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		set[tool] = struct{}{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.whitelist[server] = set
	r.whitelistEnabled = true
}

// WhitelistEnabled reports whether whitelist enforcement is active. It is false
// until SetWhitelist is called, so callers keep the legacy allow-all behavior.
func (r *Router) WhitelistEnabled() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.whitelistEnabled
}

// IsAllowed reports whether a tool is in the static whitelist. Unknown servers
// and tools are denied.
func (r *Router) IsAllowed(server, tool string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	set, ok := r.whitelist[server]
	if !ok {
		return false
	}
	_, allowed := set[tool]
	return allowed
}

// SetUsageRecorder installs the optional usage recorder notified after every
// CallTool. Passing nil disables the notification.
func (r *Router) SetUsageRecorder(rec ToolUsageRecorder) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.usageRecorder = rec
}

// usageReporter returns the currently installed recorder (may be nil).
func (r *Router) usageReporter() ToolUsageRecorder {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.usageRecorder
}

// CallTool runs call after checking capability and the whitelist, recording
// stats. Whitelist enforcement only applies after SetWhitelist has been called;
// otherwise the call is allowed to preserve the legacy behavior.
func (r *Router) CallTool(server, tool string, call func() error) error {
	if !r.capabilitySupported() {
		return fmt.Errorf("%w: client does not support dynamic tool discovery", ErrCapabilityUnsupported)
	}
	if r.WhitelistEnabled() && !r.IsAllowed(server, tool) {
		return fmt.Errorf("%w: %s", ErrToolNotAllowed, namespace(server, tool))
	}
	start := time.Now()
	err := call()
	elapsed := time.Since(start)
	r.record(server, tool, elapsed, err)
	if rec := r.usageReporter(); rec != nil {
		rec(server, tool, elapsed.Milliseconds(), err != nil)
	}
	return err
}

// Authorize evaluates the allowed predicate and records the attempt. A rejected
// tool returns ErrToolNotAllowed and is counted as an error.
func (r *Router) Authorize(server, tool string, allowed func(server, tool string) bool) error {
	start := time.Now()
	ok := allowed != nil && allowed(server, tool)
	var err error
	if !ok {
		err = fmt.Errorf("%w: %s", ErrToolNotAllowed, namespace(server, tool))
	}
	r.record(server, tool, time.Since(start), err)
	return err
}

// RecordRetry increments the retry counter for a tool.
func (r *Router) RecordRetry(server, tool string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statsFor(server, tool).Retries++
}

// Stats returns a snapshot of the statistics for a tool.
func (r *Router) Stats(server, tool string) ToolStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if st, ok := r.stats[ToolKey{Server: server, Tool: tool}]; ok {
		return *st
	}
	return ToolStats{}
}

func (r *Router) record(server, tool string, elapsed time.Duration, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.statsFor(server, tool)
	st.Calls++
	st.DurationMs += elapsed.Milliseconds()
	if err != nil {
		st.Errors++
	}
}

// statsFor returns the stats entry; caller must hold the write lock.
func (r *Router) statsFor(server, tool string) *ToolStats {
	key := ToolKey{Server: server, Tool: tool}
	st, ok := r.stats[key]
	if !ok {
		st = &ToolStats{}
		r.stats[key] = st
	}
	return st
}
