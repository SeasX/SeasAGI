package mitm

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestNoopTrustInstaller covers the three methods of noopTrustInstaller.
func TestNoopTrustInstaller(t *testing.T) {
	var ti TrustInstaller = &noopTrustInstaller{}
	if err := ti.Install([]byte("pem")); err != nil {
		t.Errorf("Install: %v", err)
	}
	if err := ti.Uninstall(); err != nil {
		t.Errorf("Uninstall: %v", err)
	}
	installed, err := ti.IsInstalled()
	if err != nil {
		t.Errorf("IsInstalled: %v", err)
	}
	if installed {
		t.Error("noop 安装器应始终报告未安装")
	}
}

// TestWriteTempPEM covers the success and failure branches of writeTempPEM.
func TestWriteTempPEM(t *testing.T) {
	pemData := []byte("-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----\n")
	path, err := writeTempPEM(pemData)
	if err != nil {
		t.Fatalf("writeTempPEM: %v", err)
	}
	defer removeTempFile(path)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read temp file: %v", err)
	}
	if string(got) != string(pemData) {
		t.Fatalf("内容不一致: got %q", string(got))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Errorf("权限 = %v, want 0600", info.Mode().Perm())
		}
	}

	// Failure branch: TMPDIR points to a non-existent directory
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	t.Setenv("TMPDIR", missing)
	t.Setenv("TMP", missing)
	t.Setenv("TEMP", missing)
	if _, err := writeTempPEM(pemData); err == nil {
		t.Error("TMPDIR 不存在时 writeTempPEM 应返回错误")
	}
}

// TestRemoveTempFile covers removeTempFile (including ignoring errors for non-existent files).
func TestRemoveTempFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	removeTempFile(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("文件应已被删除, stat err = %v", err)
	}
	// Deleting a non-existent file again must not panic
	removeTempFile(path)
}
