package security

import (
	"errors"
	"testing"
	"time"
)

// SetDetectFunc(nil) 应被忽略（保持默认检测器），nil 接收者调用不得 panic。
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
	nilD.SetDetectFunc(func(string) ([]Entity, error) { return nil, nil }) // 不应 panic
}

// 空输入直接放行，不进入检测流程。
func TestGuardedDetectorEmptyInput(t *testing.T) {
	d := NewGuardedDetector(nil, time.Second, FailClosed)
	dec := d.Scan("")
	if !dec.Allowed || dec.Status != StatusOK {
		t.Fatalf("空输入应直接放行, got %+v", dec)
	}
}

// 零值检测器（detect 为 nil）应回退到内置检测函数。
func TestGuardedDetectorZeroValueFallbackDetect(t *testing.T) {
	g := &GuardedDetector{now: time.Now, policy: FailClosed}
	dec := g.Scan("call 13800138000")
	if !dec.Allowed || dec.Status != StatusOK {
		t.Fatalf("零值检测器应回退默认检测, got %+v", dec)
	}
}

// FailOpen 策略下检测失败应放行。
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

// 缓存命中时，越界/非法 span 应被跳过重建。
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
