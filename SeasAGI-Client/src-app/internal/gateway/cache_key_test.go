package gateway

import (
	"encoding/json"
	"testing"
)

func sampleTools() []any {
	return []any{
		map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        "lookup_weather",
				"description": "Get current weather",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"city": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func TestBuildCacheKeyV2Stable(t *testing.T) {
	a := BuildCacheKeyV2("base-key", sampleTools(), "", "")
	b := BuildCacheKeyV2("base-key", sampleTools(), "", "")
	if a != b {
		t.Fatalf("identical requests must produce identical keys: %+v vs %+v", a, b)
	}
	if a.Key() != b.Key() || a.String() != a.Key() {
		t.Fatal("Key/String must be deterministic and equal")
	}
	if a.KeyVersion != DefaultCacheKeyVersion || a.PolicyVersion != DefaultCachePolicyVersion {
		t.Fatalf("expected default versions, got %+v", a)
	}
}

func TestBuildCacheKeyV2ToolSchemaChange(t *testing.T) {
	base := BuildCacheKeyV2("base-key", sampleTools(), "", "")

	changed := sampleTools()
	changed[0].(map[string]any)["function"].(map[string]any)["description"] = "Get current weather (v2)"

	other := BuildCacheKeyV2("base-key", changed, "", "")
	if base.ToolsFingerprint == other.ToolsFingerprint {
		t.Fatal("tool schema change must change the tools fingerprint")
	}
	if base.Key() == other.Key() {
		t.Fatal("tool schema change must change the cache key")
	}
}

func TestBuildCacheKeyV2VersionAndPolicy(t *testing.T) {
	base := BuildCacheKeyV2("base-key", sampleTools(), "", "")
	keyV3 := BuildCacheKeyV2("base-key", sampleTools(), "v3", "")
	policyV2 := BuildCacheKeyV2("base-key", sampleTools(), "", "policy-v2")

	if base.Key() == keyV3.Key() {
		t.Fatal("different key version must produce a different cache key")
	}
	if base.Key() == policyV2.Key() {
		t.Fatal("different policy version must produce a different cache key")
	}
	if keyV3.Key() == policyV2.Key() {
		t.Fatal("key version and policy version changes must be distinguishable")
	}
}

func TestCanonicalToolsFingerprintEmpty(t *testing.T) {
	empty := CanonicalToolsFingerprint(nil)
	if empty == "" || empty == invalidToolsFingerprint {
		t.Fatalf("empty tools must yield a fixed fingerprint, got %q", empty)
	}
	for _, v := range []any{
		[]any{},
		[]map[string]any{},
		map[string]any{},
		json.RawMessage("[]"),
		[]byte("[]"),
		"   ",
	} {
		if got := CanonicalToolsFingerprint(v); got != empty {
			t.Fatalf("empty tools variant %T must yield the empty fingerprint: got %q want %q", v, got, empty)
		}
	}

	nonEmpty := CanonicalToolsFingerprint(sampleTools())
	if nonEmpty == empty {
		t.Fatal("non-empty tools must not share the empty fingerprint")
	}
}

func TestCanonicalToolsFingerprintKeyOrderInsensitive(t *testing.T) {
	// Same schema, different JSON key order / insertion order.
	a := json.RawMessage(`{"type":"function","function":{"name":"f","description":"d"}}`)
	b := json.RawMessage(`{"function":{"description":"d","name":"f"},"type":"function"}`)
	if CanonicalToolsFingerprint(a) != CanonicalToolsFingerprint(b) {
		t.Fatal("canonical fingerprint must ignore object key order")
	}

	// Struct input must canonicalize to the same digest as the equivalent JSON.
	type toolDef struct {
		Type     string         `json:"type"`
		Function map[string]any `json:"function"`
	}
	structInput := toolDef{Type: "function", Function: map[string]any{"name": "f", "description": "d"}}
	if CanonicalToolsFingerprint(structInput) != CanonicalToolsFingerprint(a) {
		t.Fatal("struct and equivalent JSON tools must yield the same fingerprint")
	}
}

func TestCacheHitAccountRecording(t *testing.T) {
	var acc CacheHitAccount

	// Default hit accounting: one request, no quota, no cost, audit tokens retained.
	acc.RecordHit(100, 50)
	if acc.RequestCount != 1 || acc.TokenQuota != 0 || acc.CostBudget != 0 {
		t.Fatalf("default hit must count one request with zero quota/cost: %+v", acc)
	}
	if acc.AuditTokens != 150 {
		t.Fatalf("audit tokens must be retained: got %d want 150", acc.AuditTokens)
	}

	// Explicit charge accumulates all three dimensions.
	acc.Record(CacheHitCharge{RequestCount: 2, TokenQuota: 300, CostBudget: 7}, 42)
	if acc.RequestCount != 3 {
		t.Fatalf("request count: got %d want 3", acc.RequestCount)
	}
	if acc.TokenQuota != 300 {
		t.Fatalf("token quota: got %d want 300", acc.TokenQuota)
	}
	if acc.CostBudget != 7 {
		t.Fatalf("cost budget: got %d want 7", acc.CostBudget)
	}
	if acc.AuditTokens != 192 {
		t.Fatalf("audit tokens: got %d want 192", acc.AuditTokens)
	}
}

func TestCacheHitAccountNilSafe(t *testing.T) {
	var acc *CacheHitAccount
	acc.RecordHit(1, 1)
	acc.Record(CacheHitCharge{RequestCount: 1}, 1)
}
