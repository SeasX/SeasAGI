package security

import (
	"strings"
	"sync"
	"time"
)

// Stage 是 guardrail 生命周期阶段。
type Stage string

const (
	StagePreCall     Stage = "pre_call"
	StagePostCall    Stage = "post_call"
	StageLoggingOnly Stage = "logging_only"
)

// Mode 是命中后的处置方式。
type Mode string

const (
	ModeOff   Mode = "off"
	ModeWarn  Mode = "warn"
	ModeMask  Mode = "mask"
	ModeBlock Mode = "block"
)

// Finding 是一条结构化的命中记录；Sample 始终是脱敏后的片段。
type Finding struct {
	Rule     string `json:"rule"`
	Hook     string `json:"hook"`
	Stage    Stage  `json:"stage"`
	Severity string `json:"severity"`
	Mode     Mode   `json:"mode"`
	Count    int    `json:"count"`
	Sample   string `json:"sample,omitempty"`
	At       int64  `json:"at"`
}

// Result 是单个 guardrail 的执行结果。
type Result struct {
	Action    Mode      `json:"action"`
	Findings  []Finding `json:"findings,omitempty"`
	LatencyMS int64     `json:"latency_ms"`
	Hook      string    `json:"hook"`
}

// Input 是 guardrail 的输入。Messages 可被 mask 模式原地改写。
type Input struct {
	Stage    Stage
	Messages []map[string]any
	Response string
}

// Guardrail 是可注册的内容治理单元。mode 由注册表按策略传入，
// mask 模式下允许 guardrail 原地改写 Messages。
type Guardrail interface {
	Name() string
	Hook() string
	Run(in *Input, mode Mode) Result
}

// Engine 是 guardrail 注册表与执行器。
// 命中记录保存在内存环形缓冲中，供设置页展示最近命中（默认最多 100 条）。
type Engine struct {
	mu       sync.Mutex
	rules    []Guardrail
	policies map[string]Mode
	hits     []Finding
	hitsCap  int
	now      func() time.Time
}

// NewEngine 创建空注册表。
func NewEngine() *Engine {
	return &Engine{policies: make(map[string]Mode), hitsCap: 100, now: time.Now}
}

// Register 注册 guardrail；同一 name 仅保留一个。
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

// SetPolicy 设置某规则的处置方式；ModeOff 表示关闭。
func (e *Engine) SetPolicy(name string, mode Mode) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.policies[name] = mode
}

// Policy 返回规则的当前处置方式。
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

// Run 执行指定阶段的所有 guardrail，并聚合为单一结果。
// 任一规则要求阻断时，最终 Action 为 block（优先级 block > mask > warn）。
func (e *Engine) Run(stage Stage, in *Input) Result {
	if e == nil || in == nil {
		return Result{Action: ModeOff}
	}
	in.Stage = stage
	e.mu.Lock()
	rules := make([]Guardrail, len(e.rules))
	copy(rules, e.rules)
	e.mu.Unlock()

	start := e.now()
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
		for i := range res.Findings {
			res.Findings[i].Mode = mode
			res.Findings[i].Stage = stage
			res.Findings[i].Hook = rule.Hook()
			if res.Findings[i].At == 0 {
				res.Findings[i].At = e.now().Unix()
			}
		}
		out.Findings = append(out.Findings, res.Findings...)
		out.Action = stronger(out.Action, mode)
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

// RecentHits 返回最近的命中记录（最多 limit 条，按时间倒序）。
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

// ResetHits 清空命中记录。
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

// stronger 返回更强的处置方式：block > mask > warn > off。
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

// ModeFromString 把配置字符串归一为 Mode；未知值回退到 fallback。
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

// maskSample 截断敏感片段，保证日志不落原文。
func maskSample(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 40 {
		s = s[:40]
	}
	return "[REDACTED:" + s + "]"
}
