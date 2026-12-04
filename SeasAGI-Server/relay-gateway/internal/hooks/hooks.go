// Package hooks 提供 relay 请求链的内置 Hook 注册表（P2-1）。
//
// 设计边界：
//   - 只执行内置 Hook；外部 Hook 默认关闭（AllowExternal=false）。
//   - 总开关默认关闭；关闭时调用方保持原有行为，不产生额外开销。
//   - 单个 Hook 的 panic/错误默认被隔离，只有显式 FailClosed 才向主链路返回错误。
package hooks

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

// Stage 是请求链的内置阶段，顺序与文档 §3.10 一致。
type Stage string

const (
	StagePrivacy   Stage = "privacy"
	StageCache     Stage = "cache"
	StageRoute     Stage = "route"
	StageTransform Stage = "transform"
	StageUsage     Stage = "usage"
	StageBilling   Stage = "billing"
	StageTrace     Stage = "trace"
)

// AllStages 是全部内置阶段，按执行顺序排列。
var AllStages = []Stage{
	StagePrivacy, StageCache, StageRoute, StageTransform, StageUsage, StageBilling, StageTrace,
}

// Valid 判断阶段名是否合法。
func (s Stage) Valid() bool {
	switch s {
	case StagePrivacy, StageCache, StageRoute, StageTransform, StageUsage, StageBilling, StageTrace:
		return true
	}
	return false
}

// Data 是一次请求在阶段之间传递的最小上下文。
// 只承载路由与计量元数据，不包含 prompt/响应正文。
type Data struct {
	RequestID     string
	TraceID       string
	TenantID      string
	UserID        string
	DeviceID      string
	APIKeyID      string
	ChannelID     string
	ChannelType   string
	Model         string
	UpstreamModel string
	Capability    string
	Method        string
	Path          string
	ClientIP      string
	GrantID       string
	StatusCode    int
	LatencyMs     int
	InputTokens   int64
	OutputTokens  int64
	CostUSD       float64
	CostMicro     int64
	CacheStatus   string
	Ext           map[string]any
}

// Set 写入扩展字段，供内置 Hook 之间传递状态。
func (d *Data) Set(key string, value any) {
	if d == nil {
		return
	}
	if d.Ext == nil {
		d.Ext = make(map[string]any)
	}
	d.Ext[key] = value
}

// Get 读取扩展字段。
func (d *Data) Get(key string) (any, bool) {
	if d == nil || d.Ext == nil {
		return nil, false
	}
	v, ok := d.Ext[key]
	return v, ok
}

// Hook 是阶段内的一个内置处理单元。
type Hook interface {
	Name() string
	Stage() Stage
	// External 表示该 Hook 来自外部插件；默认不执行。
	External() bool
	// FailClosed 表示 Hook 失败时是否阻断主链路；默认 false（仅记录并继续）。
	FailClosed() bool
	Apply(context.Context, *Data) error
}

// FuncHook 用函数适配 Hook 接口，便于注册内置实现。
type FuncHook struct {
	HookName     string
	HookStage    Stage
	IsExternal   bool
	FailClosedOn bool
	Run          func(context.Context, *Data) error
}

func (h *FuncHook) Name() string     { return h.HookName }
func (h *FuncHook) Stage() Stage     { return h.HookStage }
func (h *FuncHook) External() bool   { return h.IsExternal }
func (h *FuncHook) FailClosed() bool { return h.FailClosedOn }

func (h *FuncHook) Apply(ctx context.Context, d *Data) error {
	if h == nil || h.Run == nil {
		return nil
	}
	return h.Run(ctx, d)
}

// Options 是注册表启动参数。
type Options struct {
	// Enabled 是总开关；默认 false，保持现有行为。
	Enabled bool
	// AllowExternal 控制是否执行 External Hook；默认 false。
	AllowExternal bool
	// DisabledStages 是显式关闭的阶段；未列出的阶段默认开启。
	DisabledStages []Stage
}

// FromEnv 从环境变量读取开关，默认全部关闭/保守配置。
func FromEnv() Options {
	return Options{
		Enabled:        envBool("SEASAGI_HOOKS_ENABLED"),
		AllowExternal:  envBool("SEASAGI_HOOKS_ALLOW_EXTERNAL"),
		DisabledStages: parseStages(os.Getenv("SEASAGI_HOOKS_DISABLED_STAGES")),
	}
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

func parseStages(raw string) []Stage {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	out := make([]Stage, 0, len(AllStages))
	for _, part := range strings.Split(raw, ",") {
		stage := Stage(strings.ToLower(strings.TrimSpace(part)))
		if stage.Valid() {
			out = append(out, stage)
		}
	}
	return out
}

// StageStats 是单个阶段的运行统计。
type StageStats struct {
	Runs    int64 `json:"runs"`
	Errors  int64 `json:"errors"`
	Skipped int64 `json:"skipped"`
	Panics  int64 `json:"panics"`
}

// StatsSnapshot 是注册表统计快照。
type StatsSnapshot map[string]StageStats

type stageCounters struct {
	runs    atomic.Int64
	errors  atomic.Int64
	skipped atomic.Int64
	panics  atomic.Int64
}

// Registry 是内置 Hook 注册表，并发安全。
type Registry struct {
	mu            sync.RWMutex
	enabled       bool
	allowExternal bool
	stages        map[Stage]bool
	hooks         map[Stage][]Hook
	names         map[string]struct{}
	stats         map[Stage]*stageCounters
}

// NewRegistry 创建注册表；零值 Options 表示总开关关闭、各阶段开启、外部关闭。
func NewRegistry(opts Options) *Registry {
	r := &Registry{
		enabled:       opts.Enabled,
		allowExternal: opts.AllowExternal,
		stages:        make(map[Stage]bool, len(AllStages)),
		hooks:         make(map[Stage][]Hook, len(AllStages)),
		names:         make(map[string]struct{}),
		stats:         make(map[Stage]*stageCounters, len(AllStages)),
	}
	for _, stage := range AllStages {
		r.stages[stage] = true
		r.stats[stage] = &stageCounters{}
	}
	for _, stage := range opts.DisabledStages {
		if stage.Valid() {
			r.stages[stage] = false
		}
	}
	return r
}

// Enabled 返回总开关状态。
func (r *Registry) Enabled() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled
}

// SetEnabled 设置总开关。
func (r *Registry) SetEnabled(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.enabled = on
	r.mu.Unlock()
}

// AllowExternal 返回是否允许执行外部 Hook。
func (r *Registry) AllowExternal() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.allowExternal
}

// SetAllowExternal 设置是否允许执行外部 Hook。
func (r *Registry) SetAllowExternal(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.allowExternal = on
	r.mu.Unlock()
}

// StageEnabled 返回某阶段是否开启。
func (r *Registry) StageEnabled(stage Stage) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	enabled, ok := r.stages[stage]
	return ok && enabled
}

// SetStageEnabled 单独开关某个阶段。
func (r *Registry) SetStageEnabled(stage Stage, on bool) {
	if r == nil || !stage.Valid() {
		return
	}
	r.mu.Lock()
	r.stages[stage] = on
	r.mu.Unlock()
}

// Register 注册内置 Hook；非法阶段、空名称、重复名称返回错误。
func (r *Registry) Register(h Hook) error {
	if r == nil {
		return fmt.Errorf("hooks: registry is nil")
	}
	if h == nil {
		return fmt.Errorf("hooks: hook is nil")
	}
	if !h.Stage().Valid() {
		return fmt.Errorf("hooks: invalid stage %q", h.Stage())
	}
	if strings.TrimSpace(h.Name()) == "" {
		return fmt.Errorf("hooks: hook name is empty")
	}
	key := string(h.Stage()) + "/" + h.Name()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.names[key]; exists {
		return fmt.Errorf("hooks: duplicate hook %q in stage %q", h.Name(), h.Stage())
	}
	r.names[key] = struct{}{}
	r.hooks[h.Stage()] = append(r.hooks[h.Stage()], h)
	return nil
}

// Run 依次执行某阶段的内置 Hook。
// 总开关或阶段关闭时直接返回 nil；外部 Hook 默认跳过；
// 单个 Hook 的 panic/错误被隔离并计入统计，只有 FailClosed Hook 会把错误返回给主链路。
func (r *Registry) Run(ctx context.Context, stage Stage, data *Data) error {
	if r == nil || data == nil {
		return nil
	}
	r.mu.RLock()
	enabled := r.enabled
	stageOn := r.stages[stage]
	allowExternal := r.allowExternal
	list := append([]Hook(nil), r.hooks[stage]...)
	counters := r.stats[stage]
	r.mu.RUnlock()
	if !enabled || !stageOn {
		return nil
	}
	for _, hook := range list {
		if hook.External() && !allowExternal {
			if counters != nil {
				counters.skipped.Add(1)
			}
			continue
		}
		if counters != nil {
			counters.runs.Add(1)
		}
		err, panicked := applySafe(ctx, hook, data)
		if panicked && counters != nil {
			counters.panics.Add(1)
		}
		if err != nil {
			if counters != nil {
				counters.errors.Add(1)
			}
			if hook.FailClosed() {
				return err
			}
		}
	}
	return nil
}

// applySafe 执行单个 Hook 并捕获 panic，保证一个 Hook 不会拖垮主链路。
func applySafe(ctx context.Context, hook Hook, data *Data) (err error, panicked bool) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("hooks: %s panicked: %v", hook.Name(), rec)
		}
	}()
	return hook.Apply(ctx, data), false
}

// HookCount 返回某阶段已注册的 Hook 数量。
func (r *Registry) HookCount(stage Stage) int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.hooks[stage])
}

// Snapshot 返回按阶段统计的副本。
func (r *Registry) Snapshot() StatsSnapshot {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(StatsSnapshot, len(r.stats))
	for stage, c := range r.stats {
		out[string(stage)] = StageStats{
			Runs:    c.runs.Load(),
			Errors:  c.errors.Load(),
			Skipped: c.skipped.Load(),
			Panics:  c.panics.Load(),
		}
	}
	return out
}
