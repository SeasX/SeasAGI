package security

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// Stage is a guardrail lifecycle stage.
type Stage string

const (
	StagePreCall     Stage = "pre_call"
	StagePostCall    Stage = "post_call"
	StageLoggingOnly Stage = "logging_only"
)

// Mode is the disposition applied on a hit.
type Mode string

const (
	ModeOff   Mode = "off"
	ModeWarn  Mode = "warn"
	ModeMask  Mode = "mask"
	ModeBlock Mode = "block"
)

// Finding is a structured hit record; Sample is always a redacted fragment.
type Finding struct {
	Rule     string `json:"rule"`
	Hook     string `json:"hook"`
	Stage    Stage  `json:"stage"`
	Severity string `json:"severity"`
	Mode     Mode   `json:"mode"`
	Count    int    `json:"count"`
	Sample   string `json:"sample,omitempty"`
	At       int64  `json:"at"`
	// ForceBlock means this hit must be handled as block, regardless of warn/mask downgrade in the policy.
	// Used for fail-closed scenarios (e.g. the model detector is unavailable, or the scan work budget is exceeded).
	ForceBlock bool `json:"-"`
}

// Result is the execution result of a single guardrail.
type Result struct {
	Action    Mode      `json:"action"`
	Findings  []Finding `json:"findings,omitempty"`
	LatencyMS int64     `json:"latency_ms"`
	Hook      string    `json:"hook"`
}

// Input is the guardrail input. Messages may be modified in place in mask mode.
type Input struct {
	Stage     Stage
	Messages  []map[string]any
	Response  string
	ToolCalls []string
}

// Guardrail is a registerable content-governance unit. mode is passed in by the
// registry according to policy; in mask mode the guardrail may rewrite Messages in place.
type Guardrail interface {
	Name() string
	Hook() string
	Run(in *Input, mode Mode) Result
}

// Engine is the guardrail registry and executor.
// Hit records are kept in an in-memory ring buffer for the settings page to show recent hits (100 by default).
type Engine struct {
	mu       sync.Mutex
	rules    []Guardrail
	policies map[string]Mode
	hits     []Finding
	hitsCap  int
	now      func() time.Time
}

// NewEngine creates an empty registry.
func NewEngine() *Engine {
	return &Engine{policies: make(map[string]Mode), hitsCap: 100, now: time.Now}
}

// Register registers a guardrail; only one guardrail is kept per name.
func (e *Engine) Register(g Guardrail) {
	if e == nil || g == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, existing := range e.rules {
		if existing.Name() == g.Name() {
			e.rules[i] = g
			return
		}
	}
	e.rules = append(e.rules, g)
}

// SetPolicy sets the disposition for a rule; ModeOff means disabled.
func (e *Engine) SetPolicy(name string, mode Mode) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policies[name] = mode
}

// Policy returns the current disposition of a rule.
func (e *Engine) Policy(name string, fallback Mode) Mode {
	if e == nil {
		return fallback
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if mode, ok := e.policies[name]; ok {
		return mode
	}
	return fallback
}

// Run executes all guardrails for the given stage and aggregates them into a single result.
// If any rule requests blocking, the final Action is block (priority block > mask > warn).
func (e *Engine) Run(stage Stage, in *Input) Result {
	if e == nil || in == nil {
		return Result{Action: ModeOff}
	}
	in.Stage = stage
	e.mu.Lock()
	rules := make([]Guardrail, len(e.rules))
	copy(rules, e.rules)
	missing := e.unregisteredPoliciesLocked(rules)
	e.mu.Unlock()

	start := e.now()

	// Fail closed: a policy that references an unregistered guardrail must not be silently ignored.
	if len(missing) > 0 {
		findings := make([]Finding, 0, len(missing))
		for _, name := range missing {
			findings = append(findings, Finding{
				Rule:     "guardrail_unregistered:" + name,
				Hook:     "guardrail_registry",
				Stage:    stage,
				Severity: "high",
				Mode:     ModeBlock,
				Count:    1,
				Sample:   maskSample(name),
				At:       e.now().Unix(),
			})
		}
		e.record(findings)
		return Result{Action: ModeBlock, Findings: findings, Hook: "guardrail_registry", LatencyMS: e.now().Sub(start).Milliseconds()}
	}

	out := Result{Action: ModeOff}
	for _, rule := range rules {
		mode := e.Policy(rule.Name(), ModeWarn)
		if mode == ModeOff {
			continue
		}
		res := rule.Run(in, mode)
		if len(res.Findings) == 0 {
			continue
		}
		ruleAction := ModeOff
		for i := range res.Findings {
			effective := mode
			if res.Findings[i].ForceBlock {
				effective = ModeBlock
			}
			res.Findings[i].Mode = effective
			res.Findings[i].Stage = stage
			res.Findings[i].Hook = rule.Hook()
			if res.Findings[i].At == 0 {
				res.Findings[i].At = e.now().Unix()
			}
			ruleAction = stronger(ruleAction, effective)
		}
		out.Findings = append(out.Findings, res.Findings...)
		out.Action = stronger(out.Action, ruleAction)
		if out.Hook == "" {
			out.Hook = rule.Hook()
		}
	}
	out.LatencyMS = e.now().Sub(start).Milliseconds()
	if len(out.Findings) > 0 {
		e.record(out.Findings)
	}
	return out
}

// unregisteredPoliciesLocked returns enabled policy names without a registered guardrail.
// The caller must hold e.mu.
func (e *Engine) unregisteredPoliciesLocked(rules []Guardrail) []string {
	known := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		known[rule.Name()] = struct{}{}
	}
	missing := make([]string, 0)
	for name, mode := range e.policies {
		if mode == ModeOff {
			continue
		}
		if _, ok := known[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

// RecentHits returns the most recent hit records (at most limit entries, newest first).
func (e *Engine) RecentHits(limit int) []Finding {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if limit <= 0 || limit > len(e.hits) {
		limit = len(e.hits)
	}
	out := make([]Finding, 0, limit)
	for i := len(e.hits) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, e.hits[i])
	}
	return out
}

// ResetHits clears the hit records.
func (e *Engine) ResetHits() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hits = nil
}

func (e *Engine) record(findings []Finding) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hits = append(e.hits, findings...)
	if len(e.hits) > e.hitsCap {
		e.hits = e.hits[len(e.hits)-e.hitsCap:]
	}
}

// stronger returns the stronger disposition: block > mask > warn > off.
func stronger(a, b Mode) Mode {
	rank := func(m Mode) int {
		switch m {
		case ModeBlock:
			return 3
		case ModeMask:
			return 2
		case ModeWarn:
			return 1
		default:
			return 0
		}
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// ModeFromString normalizes a config string into a Mode; unknown values fall back to fallback.
func ModeFromString(v string, fallback Mode) Mode {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case string(ModeOff):
		return ModeOff
	case string(ModeWarn):
		return ModeWarn
	case string(ModeMask):
		return ModeMask
	case string(ModeBlock):
		return ModeBlock
	default:
		return fallback
	}
}

// maskSample truncates the sensitive fragment so the raw text never reaches the logs.
func maskSample(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 40 {
		s = s[:40]
	}
	return "[REDACTED:" + s + "]"
}
