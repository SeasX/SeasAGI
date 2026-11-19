package mitm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TargetDescriptor is a declarative MITM target descriptor.
type TargetDescriptor struct {
	ID               string
	Name             string
	Icon             string
	Color            string
	Hosts            []string
	Port             int
	EndpointPatterns []string
	DefaultModels    []TargetModel
	Viability        string // "supported" / "investigating" / "deprecated"
}

// TargetModel is a default model supported by a target.
type TargetModel struct {
	ID    string
	Name  string
	Alias string
}

// ZedTarget is the Zed IDE MITM target.
var ZedTarget = TargetDescriptor{
	ID:               "zed",
	Name:             "Zed",
	Icon:             "bolt",
	Color:            "#EF4444",
	Hosts:            []string{"api.zed.dev"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
	},
	Viability: "supported",
}

// CursorTarget is the Cursor IDE MITM target.
var CursorTarget = TargetDescriptor{
	ID:               "cursor",
	Name:             "Cursor",
	Icon:             "cursor",
	Color:            "#000000",
	Hosts:            []string{"api2.cursor.sh"},
	Port:             443,
	EndpointPatterns: []string{"/copilot/chat/completions", "/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
	},
	Viability: "supported",
}

// CodexTarget is the Codex CLI MITM target.
var CodexTarget = TargetDescriptor{
	ID:               "codex",
	Name:             "Codex",
	Icon:             "terminal",
	Color:            "#10A37F",
	Hosts:            []string{"api.openai.com"},
	Port:             443,
	EndpointPatterns: []string{"/v1/responses", "/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
		{ID: "gpt-5.3-codex", Name: "GPT-5.3 Codex", Alias: "gpt-5.3-codex"},
	},
	Viability: "supported",
}

// CopilotTarget is the GitHub Copilot MITM target.
var CopilotTarget = TargetDescriptor{
	ID:               "copilot",
	Name:             "GitHub Copilot",
	Icon:             "copilot",
	Color:            "#24292E",
	Hosts:            []string{"api.githubcopilot.com"},
	Port:             443,
	EndpointPatterns: []string{"/chat/completions", "/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
	},
	Viability: "supported",
}

// ClaudeCodeTarget is the Claude Code MITM target.
var ClaudeCodeTarget = TargetDescriptor{
	ID:               "claude-code",
	Name:             "Claude Code",
	Icon:             "code",
	Color:            "#D97757",
	Hosts:            []string{"api.anthropic.com"},
	Port:             443,
	EndpointPatterns: []string{"/v1/messages"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "claude-opus-4.8", Name: "Claude Opus 4.8", Alias: "claude-opus-4.8"},
	},
	Viability: "supported",
}

// TraeTarget is the Trae IDE MITM target.
var TraeTarget = TargetDescriptor{
	ID:               "trae",
	Name:             "Trae",
	Icon:             "trae",
	Color:            "#7C3AED",
	Hosts:            []string{"api.trae.ai"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "gpt-5.4-mini", Name: "GPT-5.4 Mini", Alias: "gpt-5.4-mini"},
	},
	Viability: "supported",
}

// AllTargets is the ordered list of all MITM targets.
var AllTargets = []TargetDescriptor{
	CursorTarget,
	CopilotTarget,
	CodexTarget,
	ZedTarget,
	ClaudeCodeTarget,
	TraeTarget,
	WindsurfTarget,
	ContinueTarget,
	ClineTarget,
	AugmentTarget,
	CodeiumTarget,
	CodyTarget,
}

// WindsurfTarget is the Windsurf (Codeium) MITM target.
var WindsurfTarget = TargetDescriptor{
	ID:               "windsurf",
	Name:             "Windsurf",
	Icon:             "wind",
	Color:            "#3B82F6",
	Hosts:            []string{"windsurf.server.codeium.com"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions", "/api/chat"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
	},
	Viability: "supported",
}

// ContinueTarget is the Continue.dev MITM target.
var ContinueTarget = TargetDescriptor{
	ID:               "continue",
	Name:             "Continue",
	Icon:             "play",
	Color:            "#10B981",
	Hosts:            []string{"api.continue.dev"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
		{ID: "gpt-5.4-mini", Name: "GPT-5.4 Mini", Alias: "gpt-5.4-mini"},
	},
	Viability: "supported",
}

// ClineTarget is the Cline MITM target.
var ClineTarget = TargetDescriptor{
	ID:               "cline",
	Name:             "Cline",
	Icon:             "terminal",
	Color:            "#8B5CF6",
	Hosts:            []string{"api.cline.bot"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
	},
	Viability: "supported",
}

// AugmentTarget is the Augment Code MITM target.
var AugmentTarget = TargetDescriptor{
	ID:               "augment",
	Name:             "Augment",
	Icon:             "zap",
	Color:            "#F59E0B",
	Hosts:            []string{"api.augmentcode.com"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
	},
	Viability: "investigating",
}

// CodeiumTarget is the Codeium MITM target.
var CodeiumTarget = TargetDescriptor{
	ID:               "codeium",
	Name:             "Codeium",
	Icon:             "code",
	Color:            "#6366F1",
	Hosts:            []string{"server.codeium.com"},
	Port:             443,
	EndpointPatterns: []string{"/v1/chat/completions", "/api/completion"},
	DefaultModels: []TargetModel{
		{ID: "gpt-5.4", Name: "GPT-5.4", Alias: "gpt-5.4"},
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
	},
	Viability: "investigating",
}

// CodyTarget is the Sourcegraph Cody MITM target.
var CodyTarget = TargetDescriptor{
	ID:               "cody",
	Name:             "Sourcegraph Cody",
	Icon:             "search",
	Color:            "#EC4899",
	Hosts:            []string{"api.sourcegraph.com"},
	Port:             443,
	EndpointPatterns: []string{"/.api/graphql", "/v1/chat/completions"},
	DefaultModels: []TargetModel{
		{ID: "claude-sonnet-5", Name: "Claude Sonnet 5", Alias: "claude-sonnet-5"},
	},
	Viability: "investigating",
}

// ResolveTarget looks up a target by hostname (case-insensitive exact match).
func ResolveTarget(hostname string) *TargetDescriptor {
	if hostname == "" {
		return nil
	}
	h := strings.ToLower(hostname)
	merged := MergedTargets()
	for i := range merged {
		for _, host := range merged[i].Hosts {
			if strings.ToLower(host) == h {
				return &merged[i]
			}
		}
	}
	return nil
}

// ConnectionRoute is a routing decision.
type ConnectionRoute struct {
	Kind   string // "bypass" / "target" / "passthrough"
	Target *TargetDescriptor
}

// RouteConnection decides the route for a CONNECT/TLS connection.
// Priority: bypass list > known target host > passthrough.
func RouteConnection(hostname string, bypassList []string) ConnectionRoute {
	for _, b := range bypassList {
		if strings.EqualFold(b, hostname) {
			return ConnectionRoute{Kind: "bypass"}
		}
	}

	target := ResolveTarget(hostname)
	if target != nil {
		return ConnectionRoute{Kind: "target", Target: target}
	}

	return ConnectionRoute{Kind: "passthrough"}
}

// GetTargetByID returns a target by ID.
func GetTargetByID(id string) *TargetDescriptor {
	merged := MergedTargets()
	for i := range merged {
		if merged[i].ID == id {
			return &merged[i]
		}
	}
	return nil
}

// IsEndpointMatch checks whether a request path matches the target's endpoint patterns.
func IsEndpointMatch(target *TargetDescriptor, path string) bool {
	for _, pattern := range target.EndpointPatterns {
		if strings.HasPrefix(path, pattern) {
			return true
		}
	}
	return false
}

// ---- Dynamic target presets (7.3.4) ----

var (
	dynamicTargets   []TargetDescriptor
	dynamicTargetsMu sync.Mutex
)

const mitmCacheFile = ".mitm-targets-cache.json"

// FetchTargetsFromEnterprise dynamically fetches the MITM target list from the enterprise server.
// GET {ENTERPRISE_API_BASE_URL}/api/v1/mitm/targets
// Merges with the local AllTargets; enterprise config takes precedence (same ID overrides).
// Falls back to the local cache when offline.
func FetchTargetsFromEnterprise(ctx context.Context, bearerToken string) error {
	enterpriseURL := os.Getenv("ENTERPRISE_API_BASE_URL")
	if enterpriseURL == "" {
		return nil // enterprise server not configured, use local presets
	}

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, enterpriseURL+"/mitm/targets", nil)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// Network failure, try loading the cache
		if cached := loadCachedTargets(); cached != nil {
			setDynamicTargets(cached)
			return nil
		}
		return fmt.Errorf("fetch targets: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		if cached := loadCachedTargets(); cached != nil {
			setDynamicTargets(cached)
			return nil
		}
		return fmt.Errorf("enterprise API returned %d", resp.StatusCode)
	}

	var result struct {
		Data []TargetDescriptor `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	// Cache locally
	saveCachedTargets(result.Data)
	setDynamicTargets(result.Data)
	return nil
}

func setDynamicTargets(targets []TargetDescriptor) {
	dynamicTargetsMu.Lock()
	dynamicTargets = targets
	dynamicTargetsMu.Unlock()
}

// MergedTargets returns the merged list of local presets and dynamically fetched targets.
// Dynamic targets override local targets with the same ID.
func MergedTargets() []TargetDescriptor {
	dynamicTargetsMu.Lock()
	dynamic := dynamicTargets
	dynamicTargetsMu.Unlock()

	if len(dynamic) == 0 {
		return AllTargets
	}

	// Build the ID index
	dynamicIDs := make(map[string]bool, len(dynamic))
	for _, t := range dynamic {
		dynamicIDs[t.ID] = true
	}

	merged := make([]TargetDescriptor, 0, len(AllTargets)+len(dynamic))
	// Keep local targets that are not overridden by dynamic ones
	for _, t := range AllTargets {
		if !dynamicIDs[t.ID] {
			merged = append(merged, t)
		}
	}
	// Append dynamic targets
	merged = append(merged, dynamic...)
	return merged
}

func loadCachedTargets() []TargetDescriptor {
	cachePath := getCachePath()
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil
	}
	var result struct {
		Data []TargetDescriptor `json:"data"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil
	}
	return result.Data
}

func saveCachedTargets(targets []TargetDescriptor) {
	cachePath := getCachePath()
	data, err := json.Marshal(struct {
		Data []TargetDescriptor `json:"data"`
	}{Data: targets})
	if err != nil {
		return
	}
	_ = os.WriteFile(cachePath, data, 0600)
}

func getCachePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return mitmCacheFile
	}
	return filepath.Join(home, ".seasagi", mitmCacheFile)
}
