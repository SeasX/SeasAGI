package relay

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/hooks"
)

func withHookRegistry(t *testing.T, reg *hooks.Registry) {
	t.Helper()
	previous := HookRegistry()
	SetHookRegistry(reg)
	t.Cleanup(func() { SetHookRegistry(previous) })
}

func TestBuiltinRegistryCoversAllStages(t *testing.T) {
	reg := newHookRegistry(hooks.Options{Enabled: true})
	for _, stage := range hooks.AllStages {
		if reg.HookCount(stage) == 0 {
			t.Fatalf("stage %s has no builtin hook", stage)
		}
	}
}

func TestRunRequestStagesInvokesEnabledStages(t *testing.T) {
	reg := hooks.NewRegistry(hooks.Options{Enabled: true})
	var count int32
	for _, stage := range []hooks.Stage{hooks.StagePrivacy, hooks.StageCache, hooks.StageRoute, hooks.StageTransform} {
		st := stage
		_ = reg.Register(&hooks.FuncHook{
			HookName: "count-" + string(st), HookStage: st,
			Run: func(context.Context, *hooks.Data) error { atomic.AddInt32(&count, 1); return nil },
		})
	}
	withHookRegistry(t, reg)
	runRequestStages(context.Background(), hooks.Data{Model: "m"})
	if got := atomic.LoadInt32(&count); got != 4 {
		t.Fatalf("expected 4 request stages, got %d", got)
	}
}

func TestDispatchTraceUsesHooks(t *testing.T) {
	reg := hooks.NewRegistry(hooks.Options{Enabled: true})
	var usage, trace int32
	_ = reg.Register(&hooks.FuncHook{
		HookName: "usage", HookStage: hooks.StageUsage,
		Run: func(context.Context, *hooks.Data) error { atomic.AddInt32(&usage, 1); return nil },
	})
	_ = reg.Register(&hooks.FuncHook{
		HookName: "trace", HookStage: hooks.StageTrace,
		Run: func(context.Context, *hooks.Data) error { atomic.AddInt32(&trace, 1); return nil },
	})
	withHookRegistry(t, reg)

	dispatchTrace(hooks.Data{RequestID: "r1", Model: "m"})
	if atomic.LoadInt32(&usage) != 1 || atomic.LoadInt32(&trace) != 1 {
		t.Fatalf("accounting hooks not dispatched: usage=%d trace=%d", usage, trace)
	}
}

func TestDispatchTraceHonorsStageToggle(t *testing.T) {
	reg := hooks.NewRegistry(hooks.Options{Enabled: true})
	reg.SetStageEnabled(hooks.StageTrace, false)
	var usage, trace int32
	_ = reg.Register(&hooks.FuncHook{
		HookName: "usage", HookStage: hooks.StageUsage,
		Run: func(context.Context, *hooks.Data) error { atomic.AddInt32(&usage, 1); return nil },
	})
	_ = reg.Register(&hooks.FuncHook{
		HookName: "trace", HookStage: hooks.StageTrace,
		Run: func(context.Context, *hooks.Data) error { atomic.AddInt32(&trace, 1); return nil },
	})
	withHookRegistry(t, reg)

	dispatchTrace(hooks.Data{RequestID: "r2"})
	if atomic.LoadInt32(&usage) != 1 {
		t.Fatal("usage stage should still run")
	}
	if atomic.LoadInt32(&trace) != 0 {
		t.Fatal("disabled trace stage must not run")
	}
}
