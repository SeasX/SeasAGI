package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
)

const (
	// DefaultCacheKeyVersion is the composition version of the v2 cache key.
	DefaultCacheKeyVersion = "v2"
	// DefaultCachePolicyVersion identifies the cacheability/billing policy in effect.
	DefaultCachePolicyVersion = "policy-v1"
)

const (
	emptyToolsCanonicalJSON = "[]"
	invalidToolsFingerprint = "sha256:invalid"
)

var emptyToolsFingerprint = "sha256:" + sha256Hex(emptyToolsCanonicalJSON)

// canonicalToolsJSONMarshal serializes the normalized tools definition; overridable
// in tests to exercise the error path while keeping default behavior unchanged.
var canonicalToolsJSONMarshal = json.Marshal

// CacheKeyV2 is the versioned cache key composition (MAG-8).
//
// BaseKey reuses the existing request normalization (see cache.GenerateKey and
// Service.cacheKeyFor); ToolsFingerprint isolates requests by their tool/function
// schema; KeyVersion and PolicyVersion make cache invalidation explicit.
type CacheKeyV2 struct {
	KeyVersion       string `json:"key_version"`
	BaseKey          string `json:"base_key"`
	ToolsFingerprint string `json:"tools_fingerprint"`
	PolicyVersion    string `json:"policy_version"`
}

// BuildCacheKeyV2 composes a v2 cache key from an existing base key and the
// request's tools definition. Empty keyVersion/policyVersion fall back to the
// package defaults.
func BuildCacheKeyV2(baseKey string, tools any, keyVersion, policyVersion string) CacheKeyV2 {
	if keyVersion == "" {
		keyVersion = DefaultCacheKeyVersion
	}
	if policyVersion == "" {
		policyVersion = DefaultCachePolicyVersion
	}
	return CacheKeyV2{
		KeyVersion:       keyVersion,
		BaseKey:          baseKey,
		ToolsFingerprint: CanonicalToolsFingerprint(tools),
		PolicyVersion:    policyVersion,
	}
}

// Key returns the final SHA-256 cache key derived from every composition field.
func (k CacheKeyV2) Key() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		k.KeyVersion, k.BaseKey, k.ToolsFingerprint, k.PolicyVersion,
	}, "|")))
	return hex.EncodeToString(sum[:])
}

// String implements fmt.Stringer using the same digest as Key.
func (k CacheKeyV2) String() string { return k.Key() }

// CanonicalToolsFingerprint returns a stable SHA-256 fingerprint of a tools /
// function schema definition. Values are JSON round-tripped first so map key
// order and struct field order do not affect the digest. Empty tools (nil,
// empty slice/map, empty JSON array) always yield the same fixed fingerprint.
func CanonicalToolsFingerprint(tools any) string {
	normalized, err := normalizeToolsValue(tools)
	if err != nil {
		return invalidToolsFingerprint
	}
	if isEmptyToolsValue(normalized) {
		return emptyToolsFingerprint
	}
	canonical, err := canonicalToolsJSONMarshal(normalized)
	if err != nil {
		return invalidToolsFingerprint
	}
	return "sha256:" + sha256Hex(string(canonical))
}

// normalizeToolsValue round-trips arbitrary tool definitions through JSON so the
// canonical encoding sorts object keys consistently. Raw JSON bytes are decoded
// directly instead of being double-encoded.
func normalizeToolsValue(tools any) (any, error) {
	switch v := tools.(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		if len(strings.TrimSpace(string(v))) == 0 {
			return nil, nil
		}
		var out any
		if err := json.Unmarshal(v, &out); err != nil {
			return nil, err
		}
		return out, nil
	case []byte:
		if len(strings.TrimSpace(string(v))) == 0 {
			return nil, nil
		}
		var out any
		if err := json.Unmarshal(v, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	raw, err := json.Marshal(tools)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// isEmptyToolsValue reports whether the normalized tools definition carries no
// schema at all.
func isEmptyToolsValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.String:
		return strings.TrimSpace(rv.String()) == ""
	case reflect.Ptr, reflect.Interface:
		return rv.IsNil() || isEmptyToolsValue(rv.Elem().Interface())
	}
	return false
}

// CacheHitCharge describes how a single cache hit is counted under the three
// billing dimensions.
type CacheHitCharge struct {
	RequestCount int64
	TokenQuota   int64
	CostBudget   int64
}

// DefaultCacheHitCharge is the default hit accounting: one request counted,
// zero token quota, zero cost budget (cache hits are not billed).
func DefaultCacheHitCharge() CacheHitCharge {
	return CacheHitCharge{RequestCount: 1}
}

// CacheHitAccount accumulates cache-hit counters. RequestCount, TokenQuota and
// CostBudget are the billing dimensions; AuditTokens keeps the observed token
// volume for audit purposes without charging it.
type CacheHitAccount struct {
	RequestCount int64 `json:"request_count"`
	TokenQuota   int64 `json:"token_quota"`
	CostBudget   int64 `json:"cost_budget"`
	AuditTokens  int64 `json:"audit_tokens"`
}

// RecordHit records one default cache hit (request +1, quota/cost unchanged)
// and accumulates the audit-only token volume.
func (a *CacheHitAccount) RecordHit(promptTokens, completionTokens int64) {
	a.Record(DefaultCacheHitCharge(), promptTokens+completionTokens)
}

// Record applies an explicit charge to the three billing dimensions and the
// audit token counter.
func (a *CacheHitAccount) Record(charge CacheHitCharge, auditTokens int64) {
	if a == nil {
		return
	}
	a.RequestCount += charge.RequestCount
	a.TokenQuota += charge.TokenQuota
	a.CostBudget += charge.CostBudget
	if auditTokens > 0 {
		a.AuditTokens += auditTokens
	}
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
