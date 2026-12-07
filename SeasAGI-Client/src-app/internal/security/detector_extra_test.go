package security

import (
	"errors"
	"testing"
	"time"
)

// SetDetectFunc(nil) should be ignored (keeping the default detector), and calling it on a nil receiver must not panic.
func TestSetDetectFuncNilIgnored(t *testing.T) {
	d := NewGuardedDetector(nil, 0, FailClosed)
	d.SetDetectFunc(nil)

	res := d.Scan("call 13800138000")
	if !res.Allowed || res.Status != StatusOK {
		t.Fatalf("nil detect func 应回退默认检测, got %+v", res)
	}
	if len(res.Entities) != 1 || res.Entities[0].Label != LabelPhoneCN {
		t.Fatalf("默认检测结果异常: %+v", res.Entities)
	}

	var nilD *GuardedDetector
	nilD.SetDetectFunc(func(string) ([]Entity, error) { return nil, nil }) // should not panic
}

// Empty input is allowed directly without entering the detection flow.
func TestGuardedDetectorEmptyInput(t *testing.T) {
	d := NewGuardedDetector(nil, time.Second, FailClosed)
	dec := d.Scan("")
	if !dec.Allowed || dec.Status != StatusOK {
		t.Fatalf("空输入应直接放行, got %+v", dec)
	}
}

// A zero-value detector (detect is nil) should fall back to the built-in detect function.
func TestGuardedDetectorZeroValueFallbackDetect(t *testing.T) {
	g := &GuardedDetector{now: time.Now, policy: FailClosed}
	dec := g.Scan("call 13800138000")
	if !dec.Allowed || dec.Status != StatusOK {
		t.Fatalf("零值检测器应回退默认检测, got %+v", dec)
	}
}

// Under the FailOpen policy, a detection failure should allow the request.
func TestGuardedDetectorFailOpen(t *testing.T) {
	d := NewGuardedDetector(nil, time.Second, FailOpen)
	d.SetDetectFunc(func(string) ([]Entity, error) {
		return nil, errors.New("boom")
	})
	dec := d.Scan("call 13800138000")
	if !dec.Allowed || dec.Status != StatusError {
		t.Fatalf("FailOpen 应放行, got %+v", dec)
	}
}

// On a cache hit, out-of-bounds/invalid spans should be skipped during rebuild.
func TestRebuildEntitiesSkipsInvalidSpans(t *testing.T) {
	in := "hello world"
	cached := []CachedEntity{
		{Label: LabelPhoneCN, Start: -1, End: 3},
		{Label: LabelPhoneCN, Start: 2, End: 3},
		{Label: LabelPhoneCN, Start: 5, End: 3},
		{Label: LabelPhoneCN, Start: 2, End: 100},
	}
	got := rebuildEntities(in, cached)
	if len(got) != 1 {
		t.Fatalf("期望仅 1 个合法 span, got %+v", got)
	}
	if got[0].Start != 2 || got[0].End != 3 {
		t.Fatalf("保留的 span 错误: %+v", got[0])
	}
}
