package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDefaultQuotaPathUsesHome covers the default quota file path.
func TestDefaultQuotaPathUsesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(home, ".seasagi", "key_quotas.json")
	if got := DefaultQuotaPath(); got != want {
		t.Fatalf("DefaultQuotaPath = %q, want %q", got, want)
	}
}

// TestQuotaLoadSkipsNilEntries covers the branch that skips nil entries during loading.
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

// TestQuotaPersistMkdirError covers the branch where creating the persistence directory fails.
func TestQuotaPersistMkdirError(t *testing.T) {
	base := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件: %v", err)
	}
	// The parent directory of the specified path is a regular file, so MkdirAll fails.
	q := NewPersistentKeyQuota(filepath.Join(base, "sub", "key_quotas.json"))
	q.SetQuota("key-1", 10)
	// The in-memory state should still be usable logically.
	if limit, _, ok := q.GetQuota("key-1"); !ok || limit != 10 {
		t.Fatalf("内存状态应可用, ok=%v limit=%v", ok, limit)
	}
}

// TestQuotaPersistRenameError covers the branch where Rename fails (the target path already exists as a directory).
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

// TestQuotaCheckResetExpired covers the quota expiry reset branch.
func TestQuotaCheckResetExpired(t *testing.T) {
	q := NewKeyQuota()
	q.SetQuota("key-1", 5)

	q.mu.Lock()
	q.quotas["key-1"].UsedUSD = 4
	q.quotas["key-1"].ResetAt = time.Now().Add(-time.Hour)
	q.mu.Unlock()

	// GetQuota triggers the reset: used amount returns to zero.
	if _, used, ok := q.GetQuota("key-1"); !ok || used != 0 {
		t.Fatalf("过期后应重置已用量, used=%v", used)
	}

	// Charge again after reset: returns false when over quota (covers the defer persistLocked branch).
	q.mu.Lock()
	q.quotas["key-1"].ResetAt = time.Now().Add(-time.Hour)
	q.mu.Unlock()
	if q.Deduct("key-1", 100) {
		t.Fatal("重置后超额扣费应失败")
	}
}

// TestNextMonthStartDecember covers the year-crossing (December) branch.
func TestNextMonthStartDecember(t *testing.T) {
	got := nextMonthStart(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC))
	want := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("nextMonthStart = %v, want %v", got, want)
	}
}
