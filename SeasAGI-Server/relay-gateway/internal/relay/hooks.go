package relay

import (
	"context"
	"sync"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/hooks"
)

// hookRegistry is the built-in Hook registry for the community relay request chain (P2-1).
// The master switch is off by default, so existing routing/tracing/usage reporting behavior is unchanged.
var (
	hookMu  sync.RWMutex
	hookReg = newHookRegistry(hooks.FromEnv())
)

// newHookRegistry registers the community built-in Hooks: the trace stage carries tracing and usage reporting,
// and the other stages are observation-only implementations so policies can be attached stage by stage later.
func newHookRegistry(opts hooks.Options) *hooks.Registry {
	reg := hooks.NewRegistry(opts)
	_ = reg.Register(&hooks.FuncHook{
		HookName:  "community-trace-usage",
		HookStage: hooks.StageTrace,
		Run: func(_ context.Context, d *hooks.Data) error {
			recordTrace(d.TraceID, d.TenantID, d.UserID, d.DeviceID, d.ChannelID, d.Model, d.Method, d.Path,
				d.StatusCode, d.LatencyMs, d.ClientIP, d.Capability)
			return nil
		},
	})
	for _, stage := range []hooks.Stage{hooks.StagePrivacy, hooks.StageCache, hooks.StageRoute, hooks.StageTransform, hooks.StageUsage, hooks.StageBilling} {
		st := stage
		_ = reg.Register(&hooks.FuncHook{
			HookName:  "community-observer-" + string(st),
			HookStage: st,
			Run: func(_ context.Context, d *hooks.Data) error {
				// Observation-only built-in Hook: it only marks the stage as executed and never modifies the request/response.
				d.Set("hook."+string(st), true)
				return nil
			},
		})
	}
	return reg
}

// HookRegistry returns the current registry for ops endpoints or tests.
func HookRegistry() *hooks.Registry {
	hookMu.RLock()
	defer hookMu.RUnlock()
	return hookReg
}

// SetHookRegistry replaces the registry (for tests or custom deployments).
func SetHookRegistry(r *hooks.Registry) {
	hookMu.Lock()
	hookReg = r
	hookMu.Unlock()
}

// runRequestStages runs the read-only stages before forwarding; nothing is called while the master switch is off.
func runRequestStages(ctx context.Context, data hooks.Data) {
	reg := HookRegistry()
	if reg == nil || !reg.Enabled() {
		return
	}
	_ = reg.Run(ctx, hooks.StagePrivacy, &data)
	_ = reg.Run(ctx, hooks.StageCache, &data)
	_ = reg.Run(ctx, hooks.StageRoute, &data)
	_ = reg.Run(ctx, hooks.StageTransform, &data)
}

// dispatchTrace hands tracing and usage reporting to the Hook chain.
// With the master switch off it keeps the direct call so default behavior is exactly as before the upgrade.
func dispatchTrace(data hooks.Data) {
	reg := HookRegistry()
	if reg == nil || !reg.Enabled() {
		recordTrace(data.TraceID, data.TenantID, data.UserID, data.DeviceID, data.ChannelID, data.Model,
			data.Method, data.Path, data.StatusCode, data.LatencyMs, data.ClientIP, data.Capability)
		return
	}
	ctx := context.Background()
	_ = reg.Run(ctx, hooks.StageUsage, &data)
	_ = reg.Run(ctx, hooks.StageTrace, &data)
}
