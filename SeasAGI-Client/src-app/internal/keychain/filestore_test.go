package keychain

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// setupKeychainDir isolates the encrypted file store into a temporary directory to avoid polluting the real user directory.
func setupKeychainDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SEASAGI_KEYCHAIN_DIR", dir)
	return dir
}

func TestFileStoreRoundTrip(t *testing.T) {
	dir := setupKeychainDir(t)

	if err := fileStoreSave("channel_demo", "sk-plain-secret"); err != nil {
		t.Fatalf("fileStoreSave: %v", err)
	}

	got, err := fileStoreGet("channel_demo")
	if err != nil {
		t.Fatalf("fileStoreGet: %v", err)
	}
	if got != "sk-plain-secret" {
		t.Fatalf("fileStoreGet = %q, want %q", got, "sk-plain-secret")
	}

	// The ciphertext file must not contain plaintext
	path, err := entryFilePath("channel_demo")
	if err != nil {
		t.Fatalf("entryFilePath: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read entry: %v", err)
	}
	if string(raw) == "sk-plain-secret" {
		t.Fatal("凭证以明文落盘")
	}

	// The master key file must have 0600 permissions
	keyPath := filepath.Join(dir, "master.key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat master key: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != keychainFileMode {
			t.Fatalf("master key perm = %o, want %o", perm, keychainFileMode)
		}
	}

	// Same for the entry file permissions
	entryInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat entry: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := entryInfo.Mode().Perm(); perm != keychainFileMode {
			t.Fatalf("entry perm = %o, want %o", perm, keychainFileMode)
		}
	}
}

func TestFileStoreRejectsTamperedEntry(t *testing.T) {
	setupKeychainDir(t)

	if err := fileStoreSave("secret_x", "value"); err != nil {
		t.Fatalf("fileStoreSave: %v", err)
	}
	path, _ := entryFilePath("secret_x")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read entry: %v", err)
	}
	// Tamper with the last byte of the ciphertext
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, keychainFileMode); err != nil {
		t.Fatalf("write tampered entry: %v", err)
	}

	if _, err := fileStoreGet("secret_x"); err == nil {
		t.Fatal("篡改后的条目必须读取失败")
	}
}

func TestFileStoreMissingEntryReturnsError(t *testing.T) {
	setupKeychainDir(t)

	if _, err := fileStoreGet("does_not_exist"); err == nil {
		t.Fatal("不存在的条目应返回错误")
	}
}

func TestFileStoreDelete(t *testing.T) {
	setupKeychainDir(t)

	if err := fileStoreSave("tmp", "v"); err != nil {
		t.Fatalf("fileStoreSave: %v", err)
	}
	if err := fileStoreDelete("tmp"); err != nil {
		t.Fatalf("fileStoreDelete: %v", err)
	}
	if _, err := fileStoreGet("tmp"); err == nil {
		t.Fatal("删除后仍可读取")
	}
	// Repeated deletion should be idempotent
	if err := fileStoreDelete("tmp"); err != nil {
		t.Fatalf("second fileStoreDelete: %v", err)
	}
}
