package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDefaultQuotaPathUsesHome 覆盖默认配额文件路径。
func TestDefaultQuotaPathUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := filepath.Join(home, ".seasagi", "key_quotas.json")
	if got := DefaultQuotaPath(); got != want {
		t.Fatalf("DefaultQuotaPath = %q, want %q", got, want)
	}
}

// TestQuotaLoadSkipsNilEntries 覆盖加载过程中跳过 nil 条目的分支。
func TestQuotaLoadSkipsNilEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key_quotas.json")
	if err := os.WriteFile(path, []byte(`{"key-null": null, "key-ok": {"monthly_limit_usd": 5, "used_usd": 0}}`), 0o600); err != nil {
		t.Fatalf("写文件: %v", err)
	}
	q := NewPersistentKeyQuota(path)
	if _, _, ok := q.GetQuota("key-null"); ok {
		t.Fatal("nil 条目应被跳过")
	}
	if _, _, ok := q.GetQuota("key-ok"); !ok {
		t.Fatal("有效条目应被加载")
	}
}

// TestQuotaPersistMkdirError 覆盖持久化目录创建失败的分支。
func TestQuotaPersistMkdirError(t *testing.T) {
	base := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件: %v", err)
	}
	// 指定路径的父目录是一个普通文件，MkdirAll 必然失败。
	q := NewPersistentKeyQuota(filepath.Join(base, "sub", "key_quotas.json"))
	q.SetQuota("key-1", 10)
	// 逻辑上内存状态仍应可用。
	if limit, _, ok := q.GetQuota("key-1"); !ok || limit != 10 {
		t.Fatalf("内存状态应可用, ok=%v limit=%v", ok, limit)
	}
}

// TestQuotaPersistRenameError 覆盖 Rename 失败的分支（目标路径已存在为目录）。
func TestQuotaPersistRenameError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key_quotas.json")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatalf("创建目录: %v", err)
	}
	q := NewPersistentKeyQuota(path)
	q.SetQuota("key-1", 10)
	if limit, _, ok := q.GetQuota("key-1"); !ok || limit != 10 {
		t.Fatalf("内存状态应可用, ok=%v limit=%v", ok, limit)
	}
}

// TestQuotaCheckResetExpired 覆盖配额过期重置分支。
func TestQuotaCheckResetExpired(t *testing.T) {
	q := NewKeyQuota()
	q.SetQuota("key-1", 5)

	q.mu.Lock()
	q.quotas["key-1"].UsedUSD = 4
	q.quotas["key-1"].ResetAt = time.Now().Add(-time.Hour)
	q.mu.Unlock()

	// GetQuota 触发重置：已用量归零。
	if _, used, ok := q.GetQuota("key-1"); !ok || used != 0 {
		t.Fatalf("过期后应重置已用量, used=%v", used)
	}

	// 重置后再次扣费：超额时返回 false（覆盖 defer persistLocked 分支）。
	q.mu.Lock()
	q.quotas["key-1"].ResetAt = time.Now().Add(-time.Hour)
	q.mu.Unlock()
	if q.Deduct("key-1", 100) {
		t.Fatal("重置后超额扣费应失败")
	}
}

// TestNextMonthStartDecember 覆盖跨年（12 月）分支。
func TestNextMonthStartDecember(t *testing.T) {
	got := nextMonthStart(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))
	want := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("nextMonthStart = %v, want %v", got, want)
	}
}
