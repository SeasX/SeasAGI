package sync

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// ConfigBundle is the config sync bundle, containing multiple kinds of configuration.
type ConfigBundle struct {
	Settings      map[string]interface{}   `json:"settings"`
	ProviderConns []map[string]interface{} `json:"provider_connections"`
	ModelAliases  map[string]string        `json:"model_aliases"`
	Combos        []map[string]interface{} `json:"combos"`
	APIKeys       []map[string]interface{} `json:"api_keys"`
	RoutingRules  []map[string]interface{} `json:"routing_rules"`
	Version       string                   `json:"version"` // deterministic SHA-256 version hash
}

// BundleBuilder builds the config sync bundle and computes the version hash.
type BundleBuilder struct {
	mu sync.Mutex
}

// NewBundleBuilder creates a builder.
func NewBundleBuilder() *BundleBuilder {
	return &BundleBuilder{}
}

// Build builds the config sync bundle.
func (b *BundleBuilder) Build(
	settings map[string]interface{},
	providerConns []map[string]interface{},
	modelAliases map[string]string,
	combos []map[string]interface{},
	apiKeys []map[string]interface{},
	routingRules []map[string]interface{},
) (*ConfigBundle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	bundle := &ConfigBundle{
		Settings:      settings,
		ProviderConns: providerConns,
		ModelAliases:  modelAliases,
		Combos:        combos,
		APIKeys:       apiKeys,
		RoutingRules:  routingRules,
	}

	// Compute the deterministic version hash
	data, err := serializeStableJSON(bundle)
	if err != nil {
		return nil, err
	}
	bundle.Version = ComputeVersionHash(data)

	return bundle, nil
}

// serializeStableJSON serializes to deterministic JSON (sorted keys).
func serializeStableJSON(bundle *ConfigBundle) ([]byte, error) {
	// Use custom serialization to ensure key ordering
	data, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	// Re-parse and re-serialize to ensure determinism
	var raw interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return json.Marshal(stabilize(raw))
}

// stabilize recursively sorts map keys to ensure deterministic output.
func stabilize(data interface{}) interface{} {
	switch v := data.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		result := make(map[string]interface{}, len(v))
		for _, k := range keys {
			result[k] = stabilize(v[k])
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = stabilize(item)
		}
		return result
	default:
		return data
	}
}

// ConflictResult is the referential-integrity conflict detection result.
type ConflictResult struct {
	Type      string // "combo_channel_missing" / "alias_model_missing"
	Conflicts []string
}

// DetectConflicts detects referential-integrity conflicts in the config bundle.
func DetectConflicts(bundle *ConfigBundle) []ConflictResult {
	var results []ConflictResult

	// Check whether the channel referenced by a combo exists
	channelIDs := make(map[string]bool)
	for _, conn := range bundle.ProviderConns {
		if id, ok := conn["channel_id"].(string); ok {
			channelIDs[id] = true
		}
	}

	var comboConflicts []string
	for _, combo := range bundle.Combos {
		if steps, ok := combo["steps"].([]interface{}); ok {
			for _, step := range steps {
				if m, ok := step.(map[string]interface{}); ok {
					if chID, ok := m["channel_id"].(string); ok && chID != "" {
						if !channelIDs[chID] {
							comboConflicts = append(comboConflicts, chID)
						}
					}
				}
			}
		}
	}
	if len(comboConflicts) > 0 {
		results = append(results, ConflictResult{
			Type:      "combo_channel_missing",
			Conflicts: comboConflicts,
		})
	}

	// Check whether the model referenced by an alias exists
	modelSet := make(map[string]bool)
	for _, conn := range bundle.ProviderConns {
		if models, ok := conn["models"].([]interface{}); ok {
			for _, m := range models {
				if name, ok := m.(string); ok {
					modelSet[name] = true
				}
			}
		}
	}

	var aliasConflicts []string
	for alias, target := range bundle.ModelAliases {
		_ = alias
		if !modelSet[target] {
			aliasConflicts = append(aliasConflicts, target)
		}
	}
	if len(aliasConflicts) > 0 {
		results = append(results, ConflictResult{
			Type:      "alias_model_missing",
			Conflicts: aliasConflicts,
		})
	}

	return results
}

// SerializeBundle serializes the config bundle to a JSON string.
func SerializeBundle(bundle *ConfigBundle) (string, error) {
	data, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ParseBundle parses the config bundle from a JSON string.
func ParseBundle(data string) (*ConfigBundle, error) {
	var bundle ConfigBundle
	if err := json.Unmarshal([]byte(data), &bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}

// HasConflicts quickly checks whether there are conflicts.
func HasConflicts(conflicts []ConflictResult) bool {
	for _, c := range conflicts {
		if len(c.Conflicts) > 0 {
			return true
		}
	}
	return false
}

// FormatConflicts formats the conflict information as a string.
func FormatConflicts(conflicts []ConflictResult) string {
	var sb strings.Builder
	for _, c := range conflicts {
		sb.WriteString(c.Type + ": " + strings.Join(c.Conflicts, ", ") + "\n")
	}
	return sb.String()
}
