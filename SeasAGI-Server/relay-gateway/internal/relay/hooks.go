package relay

import (
	"context"
	"sync"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/hooks"
)

// hookRegistry 是社区 relay 请求链的内置 Hook 注册表（P2-1）。
// 默认总开关关闭：不改变现有路由/追踪/用量上报行为。
var (
	hookMu  sync.RWMutex
	hookReg = newHookRegistry(hooks.FromEnv())
)

// newHookRegistry 注册社区版内置 Hook：trace 阶段承载追踪与 usage 上报，
// 其余阶段为观察型实现，便于后续按阶段接入策略。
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
				// 观察型内置 Hook：仅标记阶段已执行，不修改请求/响应。
				d.Set("hook."+string(st), true)
				return nil
			},
		})
	}
	return reg
}

// HookRegistry 返回当前注册表，供运维接口或测试读取。
func HookRegistry() *hooks.Registry {
	hookMu.RLock()
	defer hookMu.RUnlock()
	return hookReg
}

// SetHookRegistry 替换注册表（测试或自建部署使用）。
func SetHookRegistry(r *hooks.Registry) {
	hookMu.Lock()
	hookReg = r
	hookMu.Unlock()
}

// runRequestStages 在转发前执行只读阶段；总开关关闭时不产生任何调用。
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

// dispatchTrace 把追踪与用量上报交给 Hook 链。
// 总开关关闭时保持原有直接调用，确保默认行为与升级前完全一致。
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
