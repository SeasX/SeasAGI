// Package hooks provides the built-in Hook registry for the relay request chain (P2-1).
//
// Design boundaries:
//   - Only built-in Hooks run; external Hooks are disabled by default (AllowExternal=false).
//   - The master switch is off by default; when off, callers keep their previous behavior with no extra overhead.
//   - A single Hook's panic/error is isolated by default; only an explicit FailClosed returns an error to the main chain.
package hooks

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

// Stage is a built-in stage of the request chain, ordered as in doc §3.10.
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

// AllStages lists every built-in stage in execution order.
var AllStages = []Stage{
	StagePrivacy, StageCache, StageRoute, StageTransform, StageUsage, StageBilling, StageTrace,
}

// Valid reports whether a stage name is valid.
func (s Stage) Valid() bool {
	switch s {
	case StagePrivacy, StageCache, StageRoute, StageTransform, StageUsage, StageBilling, StageTrace:
		return true
	}
	return false
}

// Data is the minimal per-request context passed between stages.
// It carries only routing and metering metadata, never the prompt/response body.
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

// Set writes an extension field so built-in Hooks can pass state to each other.
func (d *Data) Set(key string, value any) {
	if d == nil {
		return
	}
	if d.Ext == nil {
		d.Ext = make(map[string]any)
	}
	d.Ext[key] = value
}

// Get reads an extension field.
func (d *Data) Get(key string) (any, bool) {
	if d == nil || d.Ext == nil {
		return nil, false
	}
	v, ok := d.Ext[key]
	return v, ok
}

// Hook is one built-in processing unit within a stage.
type Hook interface {
	Name() string
	Stage() Stage
	// External marks a Hook as coming from an external plugin; not run by default.
	External() bool
	// FailClosed marks whether a Hook failure blocks the main chain; false by default (log and continue).
	FailClosed() bool
	Apply(context.Context, *Data) error
}

// FuncHook adapts a function to the Hook interface, which makes registering built-in implementations easy.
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

// Options holds the registry startup parameters.
type Options struct {
	// Enabled is the master switch; false by default to preserve existing behavior.
	Enabled bool
	// AllowExternal controls whether External Hooks run; false by default.
	AllowExternal bool
	// DisabledStages lists stages turned off explicitly; stages not listed are enabled by default.
	DisabledStages []Stage
}

// FromEnv reads the switches from environment variables, defaulting to all off / conservative settings.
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

// StageStats holds run statistics for a single stage.
type StageStats struct {
	Runs    int64 `json:"runs"`
	Errors  int64 `json:"errors"`
	Skipped int64 `json:"skipped"`
	Panics  int64 `json:"panics"`
}

// StatsSnapshot is a snapshot of registry statistics.
type StatsSnapshot map[string]StageStats

type stageCounters struct {
	runs    atomic.Int64
	errors  atomic.Int64
	skipped atomic.Int64
	panics  atomic.Int64
}

// Registry is the built-in Hook registry and is concurrency-safe.
type Registry struct {
	mu            sync.RWMutex
	enabled       bool
	allowExternal bool
	stages        map[Stage]bool
	hooks         map[Stage][]Hook
	names         map[string]struct{}
	stats         map[Stage]*stageCounters
}

// NewRegistry creates a registry; a zero-value Options means master switch off, all stages on, external off.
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

// Enabled returns the master switch state.
func (r *Registry) Enabled() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled
}

// SetEnabled sets the master switch.
func (r *Registry) SetEnabled(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.enabled = on
	r.mu.Unlock()
}

// AllowExternal reports whether external Hooks may run.
func (r *Registry) AllowExternal() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.allowExternal
}

// SetAllowExternal sets whether external Hooks may run.
func (r *Registry) SetAllowExternal(on bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.allowExternal = on
	r.mu.Unlock()
}

// StageEnabled reports whether a stage is enabled.
func (r *Registry) StageEnabled(stage Stage) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	enabled, ok := r.stages[stage]
	return ok && enabled
}

// SetStageEnabled toggles a single stage.
func (r *Registry) SetStageEnabled(stage Stage, on bool) {
	if r == nil || !stage.Valid() {
		return
	}
	r.mu.Lock()
	r.stages[stage] = on
	r.mu.Unlock()
}

// Register registers a built-in Hook; an invalid stage, empty name, or duplicate name returns an error.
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

// Run executes the built-in Hooks of a stage in order.
// Returns nil directly when the master switch or the stage is off; external Hooks are skipped by default;
// a single Hook's panic/error is isolated and counted, and only a FailClosed Hook returns the error to the main chain.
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

// applySafe runs one Hook and recovers panics so a single Hook cannot take down the main chain.
func applySafe(ctx context.Context, hook Hook, data *Data) (err error, panicked bool) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("hooks: %s panicked: %v", hook.Name(), rec)
		}
	}()
	return hook.Apply(ctx, data), false
}

// HookCount returns the number of Hooks registered for a stage.
func (r *Registry) HookCount(stage Stage) int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.hooks[stage])
}

// Snapshot returns a copy of the per-stage statistics.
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
