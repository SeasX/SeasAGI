package acp

import (
	"os/exec"
	"strings"
	"sync"
)

// AgentInfo describes a discoverable CLI agent.
type AgentInfo struct {
	Name    string
	Binary  string
	Args    []string
	Version []string // version detection args
}

// BuiltinAgents is the list of built-in supported CLI agents.
var BuiltinAgents = []AgentInfo{
	{Name: "claude", Binary: "claude", Args: []string{}, Version: []string{"--version"}},
	{Name: "codex", Binary: "codex", Args: []string{}, Version: []string{"--version"}},
	{Name: "gemini", Binary: "gemini", Args: []string{}, Version: []string{"--version"}},
	{Name: "aider", Binary: "aider", Args: []string{}, Version: []string{"--version"}},
	{Name: "qwen", Binary: "qwen", Args: []string{}, Version: []string{"--version"}},
	{Name: "goose", Binary: "goose", Args: []string{}, Version: []string{"--version"}},
	{Name: "opencode", Binary: "opencode", Args: []string{}, Version: []string{"--version"}},
	{Name: "cline", Binary: "cline", Args: []string{}, Version: []string{"--version"}},
}

// DisallowedVersionChars are characters not allowed in version commands (to prevent injection).
var DisallowedVersionChars = ";&|`$()\n\r"

// Registry manages discovery and registration of CLI agents.
type Registry struct {
	mu       sync.RWMutex
	agents   map[string]AgentInfo
	cache    map[string]bool // binary → available
	cacheTTL int64           // unix seconds
}

// NewRegistry creates a registry and loads the built-in agents.
func NewRegistry() *Registry {
	r := &Registry{
		agents: make(map[string]AgentInfo),
		cache:  make(map[string]bool),
	}
	for _, agent := range BuiltinAgents {
		r.agents[agent.Name] = agent
	}
	return r
}

// Register registers a custom agent.
func (r *Registry) Register(agent AgentInfo) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agents[agent.Name] = agent
}

// Get returns agent info.
func (r *Registry) Get(name string) (AgentInfo, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	agent, ok := r.agents[name]
	return agent, ok
}

// List returns all registered agents.
func (r *Registry) List() []AgentInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	agents := make([]AgentInfo, 0, len(r.agents))
	for _, a := range r.agents {
		agents = append(agents, a)
	}
	return agents
}

// IsVersionCommandSafe checks whether a version command is safe (no injection characters).
func IsVersionCommandSafe(cmd []string) bool {
	for _, part := range cmd {
		if strings.ContainsAny(part, DisallowedVersionChars) {
			return false
		}
	}
	return true
}

// DetectAvailable discovers which CLI agents are available (checks whether the binary exists).
func (r *Registry) DetectAvailable() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var available []string
	for name, agent := range r.agents {
		if _, err := exec.LookPath(agent.Binary); err == nil {
			available = append(available, name)
			r.cache[agent.Binary] = true
		}
	}
	return available
}

// IsAvailable checks whether the specified agent is available.
func (r *Registry) IsAvailable(name string) bool {
	r.mu.RLock()
	agent, ok := r.agents[name]
	r.mu.RUnlock()
	if !ok {
		return false
	}

	// Check the cache
	r.mu.RLock()
	if cached, ok := r.cache[agent.Binary]; ok {
		r.mu.RUnlock()
		return cached
	}
	r.mu.RUnlock()

	// Probe for real
	_, err := exec.LookPath(agent.Binary)
	available := err == nil

	r.mu.Lock()
	r.cache[agent.Binary] = available
	r.mu.Unlock()

	return available
}
