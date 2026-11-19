package security

import (
	"strings"
	"sync"
)

// ToolPolicyMode is the tool policy mode.
type ToolPolicyMode int

const (
	// ToolPolicyDisabled applies no restriction (default)
	ToolPolicyDisabled ToolPolicyMode = iota
	// ToolPolicyAllowlist only allows tools in the allowlist
	ToolPolicyAllowlist
	// ToolPolicyDenylist blocks tools in the denylist
	ToolPolicyDenylist
)

// ToolPolicy is the tool policy configuration.
type ToolPolicy struct {
	mu        sync.RWMutex
	mode      ToolPolicyMode
	allowlist map[string]bool
	denylist  map[string]bool
}

// NewToolPolicy creates a default policy (disabled).
func NewToolPolicy() *ToolPolicy {
	return &ToolPolicy{
		mode:      ToolPolicyDisabled,
		allowlist: make(map[string]bool),
		denylist:  make(map[string]bool),
	}
}

// SetMode sets the policy mode.
func (p *ToolPolicy) SetMode(mode ToolPolicyMode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mode = mode
}

// SetAllowlist sets the allowlist.
func (p *ToolPolicy) SetAllowlist(tools []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.allowlist = make(map[string]bool)
	for _, t := range tools {
		p.allowlist[strings.ToLower(t)] = true
	}
}

// SetDenylist sets the denylist.
func (p *ToolPolicy) SetDenylist(tools []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.denylist = make(map[string]bool)
	for _, t := range tools {
		p.denylist[strings.ToLower(t)] = true
	}
}

// ToolPolicyResult is the policy evaluation result.
type ToolPolicyResult struct {
	Allowed bool
	Denied  []string // Names of the denied tools
}

// Evaluate evaluates whether a list of tool names passes the policy.
func (p *ToolPolicy) Evaluate(toolNames []string) ToolPolicyResult {
	p.mu.RLock()
	defer p.mu.RUnlock()

	result := ToolPolicyResult{Allowed: true}

	switch p.mode {
	case ToolPolicyDisabled:
		// No restriction
		return result

	case ToolPolicyAllowlist:
		for _, name := range toolNames {
			lower := strings.ToLower(name)
			if !p.allowlist[lower] {
				result.Denied = append(result.Denied, name)
			}
		}

	case ToolPolicyDenylist:
		for _, name := range toolNames {
			lower := strings.ToLower(name)
			if p.denylist[lower] {
				result.Denied = append(result.Denied, name)
			}
		}
	}

	if len(result.Denied) > 0 {
		result.Allowed = false
	}
	return result
}

// ValidateToolsInRequest extracts tool names from an OpenAI request body and evaluates them.
// body is the parsed JSON map.
func (p *ToolPolicy) ValidateToolsInRequest(body map[string]interface{}) ToolPolicyResult {
	toolNames := ExtractToolNames(body)
	return p.Evaluate(toolNames)
}

// ExtractToolNames extracts tool names from an OpenAI request body.
// Supports the tools array, the functions array, and tool_choice.
func ExtractToolNames(body map[string]interface{}) []string {
	var names []string

	// Extract from the tools array
	if tools, ok := body["tools"].([]interface{}); ok {
		for _, tool := range tools {
			if m, ok := tool.(map[string]interface{}); ok {
				if fn, ok := m["function"].(map[string]interface{}); ok {
					if name, ok := fn["name"].(string); ok {
						names = append(names, name)
					}
				}
				// Use type directly as the tool name (e.g. code_interpreter)
				if typ, ok := m["type"].(string); ok && typ != "function" {
					names = append(names, typ)
				}
			}
		}
	}

	// Extract from the functions array (legacy format)
	if functions, ok := body["functions"].([]interface{}); ok {
		for _, fn := range functions {
			if m, ok := fn.(map[string]interface{}); ok {
				if name, ok := m["name"].(string); ok {
					names = append(names, name)
				}
			}
		}
	}

	// Extract from tool_choice
	if tc, ok := body["tool_choice"].(map[string]interface{}); ok {
		if fn, ok := tc["function"].(map[string]interface{}); ok {
			if name, ok := fn["name"].(string); ok {
				names = append(names, name)
			}
		}
	}

	return names
}
