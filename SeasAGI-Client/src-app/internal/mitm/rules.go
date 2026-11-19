package mitm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Rules manages the set of domains to intercept. Thread-safe.
//
// Effective domains = baseline domains (vendor APIs + supported targets' Hosts) ∪ user-added − user-removed.
// User additions/removals can be persisted to a local file via SetStorePath + Save/Load and remain effective across restarts;
// the baseline domains are re-derived on each startup, ensuring newly added/enterprise-delivered supported targets are intercepted automatically.
type Rules struct {
	mu   sync.RWMutex
	path string // persistence file path; empty means no persistence

	base    []string        // baseline domains (ordered)
	added   []string        // user-added domains (ordered)
	removed map[string]bool // user-removed domains (override baseline)

	set  map[string]bool // derived: effective set
	list []string        // derived: effective ordered list
}

// persistPayload is the content of the persistence file: it records only user changes, not the full list.
type persistPayload struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// vendorAPIDomains is the list of vendor LLM API domains (not IDE-specific).
var vendorAPIDomains = []string{
	// International vendor APIs
	"api.openai.com",
	"api.anthropic.com",
	"generativelanguage.googleapis.com",
	"api.deepseek.com",
	"api.x.ai",
	"openrouter.ai",

	// Domestic (Chinese) vendor APIs
	"open.bigmodel.cn",              // Zhipu GLM
	"api.moonshot.cn",               // Moonshot Kimi
	"api.minimax.chat",              // MiniMax
	"api.xiaomimimo.com",            // Xiaomi MiMo
	"ark.cn-beijing.volces.com",     // ByteDance Doubao
	"api.hunyuan.cloud.tencent.com", // Tencent Hunyuan
	"dashscope.aliyuncs.com",        // Alibaba Qwen/Bailian
	"qianfan.baidubce.com",          // Baidu ERNIE
	"spark-api-open.xf-yun.com",     // iFlytek
	"api.coze.cn",                   // Coze
	"api.baichuan-ai.com",           // Baichuan
	"api.stepfun.com",               // StepFun
	"api.sensenova.cn",              // SenseTime
}

// defaultRuleDomains is the default interception domain list.
// Derived from "vendor API domains" ∪ "Hosts of IDE targets with viability=supported",
// ensuring targets shown as "supported" in the frontend always fall within the interception list (display and effect stay consistent).
var defaultRuleDomains = DefaultBaseDomains()

// DefaultBaseDomains returns the baseline domains that should always be intercepted:
// vendor API domains + the Hosts of all targets with viability=supported (including enterprise dynamic ones).
func DefaultBaseDomains() []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(vendorAPIDomains)+len(AllTargets))
	add := func(d string) {
		n := normalizeDomain(d)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, d := range vendorAPIDomains {
		add(d)
	}
	for _, t := range MergedTargets() {
		if t.Viability != "supported" {
			continue
		}
		for _, h := range t.Hosts {
			add(h)
		}
	}
	return out
}

// normalizeDomain normalizes a domain: trim leading/trailing whitespace + lowercase.
// Interception matching always uses the normalized value, avoiding missed interceptions due to case/whitespace differences.
func normalizeDomain(d string) string {
	return strings.ToLower(strings.TrimSpace(d))
}

// NewRules creates an empty rule set.
func NewRules() *Rules {
	r := &Rules{removed: map[string]bool{}}
	r.rebuild()
	return r
}

// NewRulesWithBase creates a rule set using the specified domains as the baseline.
func NewRulesWithBase(base []string) *Rules {
	r := NewRules()
	r.SetBase(base)
	return r
}

// NewDefaultRules creates a rule set preloaded with AI API domains.
func NewDefaultRules() *Rules {
	return NewRulesWithBase(defaultRuleDomains)
}

// SetBase sets the baseline domains, preserving the user's existing additions/removals.
func (r *Rules) SetBase(domains []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.base = make([]string, 0, len(domains))
	for _, d := range domains {
		if n := normalizeDomain(d); n != "" {
			r.base = append(r.base, n)
		}
	}
	r.rebuild()
}

// SetStorePath sets the persistence file path. An empty string means no persistence.
func (r *Rules) SetStorePath(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.path = path
}

// Load restores the user's additions/removals from the persistence file. If the file does not exist, it is treated as no custom changes.
func (r *Rules) Load() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.path == "" {
		return nil
	}
	data, err := os.ReadFile(r.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read rules file: %w", err)
	}
	var p persistPayload
	if err := json.Unmarshal(data, &p); err != nil {
		return fmt.Errorf("parse rules file: %w", err)
	}
	r.added = nil
	for _, d := range p.Added {
		r.added = appendUnique(r.added, normalizeDomain(d))
	}
	r.removed = make(map[string]bool, len(p.Removed))
	for _, d := range p.Removed {
		if n := normalizeDomain(d); n != "" {
			r.removed[n] = true
		}
	}
	r.rebuild()
	return nil
}

// Save writes the user's changes to the persistence file. No-op when no path is set.
func (r *Rules) Save() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return fmt.Errorf("mkdir rules dir: %w", err)
	}
	removed := make([]string, 0, len(r.removed))
	for d := range r.removed {
		removed = append(removed, d)
	}
	sort.Strings(removed)
	data, err := json.MarshalIndent(persistPayload{Added: r.added, Removed: removed}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal rules: %w", err)
	}
	if err := os.WriteFile(r.path, data, 0o600); err != nil {
		return fmt.Errorf("write rules file: %w", err)
	}
	return nil
}

// Match checks whether host hits the interception rules (exact match after normalization).
func (r *Rules) Match(host string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.set[normalizeDomain(host)]
}

// Add adds an intercepted domain (user-added). Idempotent.
func (r *Rules) Add(domain string) {
	n := normalizeDomain(domain)
	if n == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.removed, n)
	r.added = appendUnique(r.added, n)
	r.rebuild()
}

// Remove removes an intercepted domain (user-removed, overrides baseline). Idempotent.
func (r *Rules) Remove(domain string) {
	n := normalizeDomain(domain)
	if n == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.added = removeString(r.added, n)
	r.removed[n] = true
	r.rebuild()
}

// List returns a copy of the ordered domain list.
func (r *Rules) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]string, len(r.list))
	copy(result, r.list)
	return result
}

// Count returns the current number of rules.
func (r *Rules) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.list)
}

// rebuild recomputes set and list from base/added/removed. Caller must hold the lock.
func (r *Rules) rebuild() {
	set := make(map[string]bool, len(r.base)+len(r.added))
	list := make([]string, 0, len(r.base)+len(r.added))
	appendDomain := func(d string) {
		n := normalizeDomain(d)
		if n == "" || r.removed[n] || set[n] {
			return
		}
		set[n] = true
		list = append(list, n)
	}
	for _, d := range r.base {
		appendDomain(d)
	}
	for _, d := range r.added {
		appendDomain(d)
	}
	r.set = set
	r.list = list
}

func appendUnique(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, e := range list {
		if e == v {
			return list
		}
	}
	return append(list, v)
}

func removeString(list []string, v string) []string {
	for i, e := range list {
		if e == v {
			return append(list[:i:i], list[i+1:]...)
		}
	}
	return list
}
