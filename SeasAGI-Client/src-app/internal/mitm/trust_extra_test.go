package mitm

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNoopTrustInstaller 覆盖 noopTrustInstaller 的三个方法。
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

// TestWriteTempPEM 覆盖 writeTempPEM 的成功与失败分支。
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
	if info.Mode().Perm() != 0o600 {
		t.Errorf("权限 = %v, want 0600", info.Mode().Perm())
	}

	// 失败分支：TMPDIR 指向不存在的目录
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := writeTempPEM(pemData); err == nil {
		t.Error("TMPDIR 不存在时 writeTempPEM 应返回错误")
	}
}

// TestRemoveTempFile 覆盖 removeTempFile（含对不存在文件忽略错误）。
func TestRemoveTempFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	removeTempFile(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("文件应已被删除, stat err = %v", err)
	}
	// 再次删除不存在的文件不应 panic
	removeTempFile(path)
}
