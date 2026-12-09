//go:build darwin

package mitm

import (
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubSecurityRun replaces the securityRun implementation and restores it automatically when the test ends.
func stubSecurityRun(t *testing.T, fn func(args ...string) error) {
	t.Helper()
	orig := securityRun
	securityRun = fn
	t.Cleanup(func() { securityRun = orig })
}

// stubSecurityCombinedOutput replaces the securityCombinedOutput implementation.
func stubSecurityCombinedOutput(t *testing.T, fn func(args ...string) ([]byte, error)) {
	t.Helper()
	orig := securityCombinedOutput
	securityCombinedOutput = fn
	t.Cleanup(func() { securityCombinedOutput = orig })
}

// testCAPEM generates a real CA PEM for fingerprint-related test cases.
func testCAPEM(t *testing.T) []byte {
	t.Helper()
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	pemBytes, err := ca.PEMBytes()
	if err != nil {
		t.Fatalf("PEMBytes: %v", err)
	}
	return pemBytes
}

func TestDarwinUserKeychainPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	if got := darwinUserKeychainPath(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	if got := darwinUserKeychainPath(); got != "login.keychain-db" {
		t.Fatalf("HOME 为空时应回退为 login.keychain-db，实际 %q", got)
	}
}

func TestIsDarwinPermissionErr(t *testing.T) {
	if isDarwinPermissionErr(nil) {
		t.Fatal("nil 应为 false")
	}
	cases := []struct {
		msg  string
		want bool
	}{
		{"user interaction is not allowed", true},
		{"Authorization failed", true},
		{"auth failed", true},
		{"permission denied", true},
		{"something else entirely", false},
	}
	for _, c := range cases {
		if got := isDarwinPermissionErr(errors.New(c.msg)); got != c.want {
			t.Fatalf("%q: got %v, want %v", c.msg, got, c.want)
		}
	}
}

func TestPEMSHA256FingerprintParseError(t *testing.T) {
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")})
	if _, err := pemSHA256Fingerprint(block); err == nil {
		t.Fatal("合法 PEM 块但证书字节非法时应返回解析错误")
	}
}

func TestDarwinTrustIsInstalled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}

	// Return true as soon as the first keychain hits
	var n int
	stubSecurityRun(t, func(args ...string) error {
		n++
		if n == 1 {
			return nil
		}
		return errors.New("not found")
	})
	ok, err := d.IsInstalled()
	if err != nil || !ok {
		t.Fatalf("got (%v, %v), want (true, nil)", ok, err)
	}

	// Return false when none hit
	stubSecurityRun(t, func(args ...string) error { return errors.New("not found") })
	ok, err = d.IsInstalled()
	if err != nil || ok {
		t.Fatalf("got (%v, %v), want (false, nil)", ok, err)
	}
}

func TestDarwinInstallToKeychain(t *testing.T) {
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) { return nil, nil })
	if err := d.installToKeychain("login.keychain-db", "/tmp/ca.pem"); err != nil {
		t.Fatalf("installToKeychain: %v", err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("denied"), errors.New("exit status 1")
	})
	if err := d.installToKeychain("login.keychain-db", "/tmp/ca.pem"); err == nil {
		t.Fatal("命令失败时应返回错误")
	}
}

func TestDarwinUninstallFromKeychain(t *testing.T) {
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) { return nil, nil })
	if err := d.uninstallFromKeychain("login.keychain-db"); err != nil {
		t.Fatalf("uninstallFromKeychain: %v", err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("could not be found"), errors.New("exit status 44")
	})
	if err := d.uninstallFromKeychain("login.keychain-db"); err != nil {
		t.Fatalf("证书不存在应视为成功，实际 %v", err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("permission denied"), errors.New("exit status 1")
	})
	if err := d.uninstallFromKeychain("login.keychain-db"); err == nil {
		t.Fatal("权限错误应返回错误")
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("boom"), errors.New("exit status 1")
	})
	if err := d.uninstallFromKeychain("login.keychain-db"); err == nil {
		t.Fatal("其他错误应返回错误")
	}
}

func TestDarwinKeychainHasFingerprint(t *testing.T) {
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) { return []byte("ABCDEF"), nil })
	ok, err := darwinKeychainHasFingerprint("login.keychain-db", "label", "abcdef")
	if err != nil || !ok {
		t.Fatalf("指纹命中应为 (true, nil)，实际 (%v, %v)", ok, err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) { return []byte("XXXX"), nil })
	ok, err = darwinKeychainHasFingerprint("login.keychain-db", "label", "abcdef")
	if err != nil || ok {
		t.Fatalf("指纹未命中应为 (false, nil)，实际 (%v, %v)", ok, err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("could not be found"), errors.New("exit status 44")
	})
	ok, err = darwinKeychainHasFingerprint("login.keychain-db", "label", "abcdef")
	if err != nil || ok {
		t.Fatalf("未找到证书应为 (false, nil)，实际 (%v, %v)", ok, err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("  "), errors.New("exit status 1")
	})
	ok, err = darwinKeychainHasFingerprint("login.keychain-db", "label", "abcdef")
	if err != nil || ok {
		t.Fatalf("空输出应为 (false, nil)，实际 (%v, %v)", ok, err)
	}

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("kaboom"), errors.New("exit status 1")
	})
	if _, err = darwinKeychainHasFingerprint("login.keychain-db", "label", "abcdef"); err == nil {
		t.Fatal("其他错误应返回错误")
	}
}

func TestDarwinTrustUninstall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}

	// Both keychain deletions succeed
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) { return nil, nil })
	if err := d.Uninstall(); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}

	// User keychain not found -> success; system keychain permission error -> ignored
	var n int
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		n++
		if n == 1 {
			return []byte("The specified item could not be found"), errors.New("exit status 44")
		}
		return []byte("permission denied"), errors.New("exit status 1")
	})
	if err := d.Uninstall(); err != nil {
		t.Fatalf("系统钥匙串权限错误应被忽略，实际 %v", err)
	}

	// A generic user keychain error -> return the error
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("boom"), errors.New("exit status 1")
	})
	if err := d.Uninstall(); err == nil {
		t.Fatal("用户钥匙串删除失败应返回错误")
	}
}

// TestDarwinIsInstalledFingerprintError covers isInstalledFingerprint's error branch when the command errors.
func TestDarwinIsInstalledFingerprintError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		return []byte("kaboom"), errors.New("exit status 1")
	})
	ok, err := d.isInstalledFingerprint("ABCDEF")
	if err == nil || ok {
		t.Fatalf("命令错误时应返回 (false, err)，实际 (%v, %v)", ok, err)
	}
}

func TestDarwinTrustInstallAlreadyInstalled(t *testing.T) {
	pemBytes := testCAPEM(t)
	fp, err := pemSHA256Fingerprint(pemBytes)
	if err != nil {
		t.Fatalf("pemSHA256Fingerprint: %v", err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	var installCalls int
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "add-trusted-cert" {
			installCalls++
		}
		return []byte(fp), nil
	})

	d := &darwinTrustInstaller{certLabel: darwinCertLabel}
	if err := d.Install(pemBytes); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if installCalls != 0 {
		t.Fatalf("指纹已存在时不应重复安装，add-trusted-cert 调用 %d 次", installCalls)
	}
}

func TestDarwinTrustInstallFresh(t *testing.T) {
	pemBytes := testCAPEM(t)
	fp, err := pemSHA256Fingerprint(pemBytes)
	if err != nil {
		t.Fatalf("pemSHA256Fingerprint: %v", err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	var findCalls int
	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, nil
		}
		switch args[0] {
		case "find-certificate":
			findCalls++
			if findCalls <= 2 { // first check before install: no fingerprint
				return []byte("no cert"), nil
			}
			return []byte(fp), nil // check after install: hit
		case "delete-certificate":
			return []byte("could not be found"), errors.New("exit status 44")
		default: // add-trusted-cert
			return nil, nil
		}
	})

	d := &darwinTrustInstaller{certLabel: darwinCertLabel}
	if err := d.Install(pemBytes); err != nil {
		t.Fatalf("Install: %v", err)
	}
}

func TestDarwinTrustInstallVerificationFails(t *testing.T) {
	pemBytes := testCAPEM(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	stubSecurityCombinedOutput(t, func(args ...string) ([]byte, error) {
		if len(args) > 0 {
			switch args[0] {
			case "find-certificate":
				return []byte("no cert"), nil
			case "delete-certificate":
				return []byte("could not be found"), errors.New("exit status 44")
			}
		}
		return nil, nil
	})

	d := &darwinTrustInstaller{certLabel: darwinCertLabel}
	if err := d.Install(pemBytes); err == nil {
		t.Fatal("安装后校验失败应返回错误")
	}
}

func TestDarwinTrustInstallInvalidPEM(t *testing.T) {
	d := &darwinTrustInstaller{certLabel: darwinCertLabel}
	if err := d.Install([]byte("not-a-cert")); err == nil {
		t.Fatal("非法 PEM 应返回错误")
	}
}

func TestNewTrustInstallerDarwin(t *testing.T) {
	ti := NewTrustInstaller()
	if _, ok := ti.(*darwinTrustInstaller); !ok {
		t.Fatalf("darwin 下应返回 *darwinTrustInstaller，实际 %T", ti)
	}
	if strings.TrimSpace(darwinCertLabel) == "" {
		t.Fatal("darwinCertLabel 不应为空")
	}
}
