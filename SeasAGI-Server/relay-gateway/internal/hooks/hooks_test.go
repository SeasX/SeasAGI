package hooks

import (
	"context"
	"errors"
	"testing"
)

func countHook(name string, stage Stage, counter *int32) *FuncHook {
	return &FuncHook{
		HookName:  name,
		HookStage: stage,
		Run: func(context.Context, *Data) error {
			*counter++
			return nil
		},
	}
}

func TestMasterSwitchKeepsBehaviorOff(t *testing.T) {
	reg := NewRegistry(Options{})
	var runs int32
	if err := reg.Register(countHook("a", StagePrivacy, &runs)); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.Run(context.Background(), StagePrivacy, &Data{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if runs != 0 {
		t.Fatalf("master off must not run hooks, got %d", runs)
	}
	reg.SetEnabled(true)
	if err := reg.Run(context.Background(), StagePrivacy, &Data{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if runs != 1 {
		t.Fatalf("master on must run hook once, got %d", runs)
	}
}

func TestStageToggle(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	var privacy, route int32
	_ = reg.Register(countHook("p", StagePrivacy, &privacy))
	_ = reg.Register(countHook("r", StageRoute, &route))

	reg.SetStageEnabled(StageRoute, false)
	_ = reg.Run(context.Background(), StagePrivacy, &Data{})
	_ = reg.Run(context.Background(), StageRoute, &Data{})
	if privacy != 1 || route != 0 {
		t.Fatalf("stage toggle failed: privacy=%d route=%d", privacy, route)
	}
	if reg.StageEnabled(StageRoute) {
		t.Fatal("route stage should be disabled")
	}
}

func TestExternalHookDisabledByDefault(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	var external, builtin int32
	_ = reg.Register(&FuncHook{
		HookName: "ext", HookStage: StageTrace, IsExternal: true,
		Run: func(context.Context, *Data) error { external++; return nil },
	})
	_ = reg.Register(countHook("builtin", StageTrace, &builtin))

	_ = reg.Run(context.Background(), StageTrace, &Data{})
	if external != 0 || builtin != 1 {
		t.Fatalf("external must be skipped by default: ext=%d builtin=%d", external, builtin)
	}
	reg.SetAllowExternal(true)
	_ = reg.Run(context.Background(), StageTrace, &Data{})
	if external != 1 {
		t.Fatalf("external must run when allowed, got %d", external)
	}
}

func TestPanicIsolatedAndCounted(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	var after int32
	_ = reg.Register(&FuncHook{
		HookName: "boom", HookStage: StageUsage,
		Run: func(context.Context, *Data) error { panic("boom") },
	})
	_ = reg.Register(countHook("after", StageUsage, &after))

	if err := reg.Run(context.Background(), StageUsage, &Data{}); err != nil {
		t.Fatalf("panic must be isolated, got %v", err)
	}
	if after != 1 {
		t.Fatalf("hook after panic should still run, got %d", after)
	}
	stats := reg.Snapshot()[string(StageUsage)]
	if stats.Panics != 1 || stats.Errors != 1 {
		t.Fatalf("panic stats mismatch: %+v", stats)
	}
}

func TestFailClosedPropagates(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	var after int32
	_ = reg.Register(&FuncHook{
		HookName: "strict", HookStage: StageBilling, FailClosedOn: true,
		Run: func(context.Context, *Data) error { return errors.New("denied") },
	})
	_ = reg.Register(countHook("after", StageBilling, &after))

	if err := reg.Run(context.Background(), StageBilling, &Data{}); err == nil {
		t.Fatal("fail-closed hook must block the chain")
	}
	if after != 0 {
		t.Fatalf("hooks after a fail-closed error must not run, got %d", after)
	}
}

func TestErrorWithoutFailClosedContinues(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	var after int32
	_ = reg.Register(&FuncHook{
		HookName: "soft", HookStage: StageTrace,
		Run: func(context.Context, *Data) error { return errors.New("soft failure") },
	})
	_ = reg.Register(countHook("after", StageTrace, &after))

	if err := reg.Run(context.Background(), StageTrace, &Data{}); err != nil {
		t.Fatalf("soft error must not block, got %v", err)
	}
	if after != 1 {
		t.Fatalf("hook after soft error should run, got %d", after)
	}
	if stats := reg.Snapshot()[string(StageTrace)]; stats.Errors != 1 {
		t.Fatalf("soft error should be counted: %+v", stats)
	}
}

func TestRegisterValidation(t *testing.T) {
	reg := NewRegistry(Options{Enabled: true})
	if err := reg.Register(nil); err == nil {
		t.Fatal("nil hook must be rejected")
	}
	if err := reg.Register(&FuncHook{HookName: "x", HookStage: "unknown"}); err == nil {
		t.Fatal("invalid stage must be rejected")
	}
	if err := reg.Register(&FuncHook{HookName: "", HookStage: StageRoute}); err == nil {
		t.Fatal("empty name must be rejected")
	}
	hook := &FuncHook{HookName: "dup", HookStage: StageRoute}
	if err := reg.Register(hook); err != nil {
		t.Fatalf("first register: %v", err)
	}
	if err := reg.Register(hook); err == nil {
		t.Fatal("duplicate hook must be rejected")
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("SEASAGI_HOOKS_ENABLED", "true")
	t.Setenv("SEASAGI_HOOKS_ALLOW_EXTERNAL", "1")
	t.Setenv("SEASAGI_HOOKS_DISABLED_STAGES", "cache, trace, unknown")
	opts := FromEnv()
	if !opts.Enabled || !opts.AllowExternal {
		t.Fatalf("env switches not parsed: %+v", opts)
	}
	reg := NewRegistry(opts)
	if reg.StageEnabled(StageCache) || reg.StageEnabled(StageTrace) {
		t.Fatal("disabled stages should be off")
	}
	if !reg.StageEnabled(StageRoute) {
		t.Fatal("route stage should stay on")
	}
}

func TestDataExt(t *testing.T) {
	var out string
	reg := NewRegistry(Options{Enabled: true})
	_ = reg.Register(&FuncHook{
		HookName: "set", HookStage: StageTransform,
		Run: func(_ context.Context, d *Data) error { d.Set("k", "v"); return nil },
	})
	_ = reg.Register(&FuncHook{
		HookName: "get", HookStage: StageTransform,
		Run: func(_ context.Context, d *Data) error {
			if v, ok := d.Get("k"); ok {
				out, _ = v.(string)
			}
			return nil
		},
	})
	_ = reg.Run(context.Background(), StageTransform, &Data{})
	if out != "v" {
		t.Fatalf("Ext should be shared across hooks in a stage, got %q", out)
	}
}
