package mitm

import (
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestNewCAEmptyDir 覆盖 NewCA 的 certDir 为空错误分支。
func TestNewCAEmptyDir(t *testing.T) {
	if _, err := NewCA(""); err == nil {
		t.Fatal("certDir 为空时应返回错误")
	}
}

// TestNewCAInvalidDir 覆盖 NewCA 的 MkdirAll 失败分支（父路径是普通文件）。
func TestNewCAInvalidDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := NewCA(filepath.Join(file, "sub")); err == nil {
		t.Fatal("父路径为文件时 MkdirAll 应失败")
	}
}

// TestEnsureCAIdempotent 覆盖 EnsureCA 已加载分支。
func TestEnsureCAIdempotent(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("首次 EnsureCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("二次 EnsureCA 应为空操作: %v", err)
	}
}

// TestCACertAndCertPool 覆盖 CACert / CertPool 的正常与未初始化分支。
func TestCACertAndCertPool(t *testing.T) {
	// 未初始化：两者均返回 nil
	empty := &CertificateAuthority{}
	if empty.CACert() != nil {
		t.Error("未初始化时 CACert 应为 nil")
	}
	if empty.CertPool() != nil {
		t.Error("未初始化时 CertPool 应为 nil")
	}
	if _, err := empty.PEMBytes(); err == nil {
		t.Error("未初始化时 PEMBytes 应返回错误")
	}

	// 已初始化
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	if ca.CACert() == nil {
		t.Error("已初始化时 CACert 不应为 nil")
	}
	if ca.CertPool() == nil {
		t.Error("已初始化时 CertPool 不应为 nil")
	}
}

// TestSignLeafCertNotInitialized 覆盖 CA 未初始化错误分支。
func TestSignLeafCertNotInitialized(t *testing.T) {
	ca := &CertificateAuthority{cache: map[string]*cachedCert{}}
	if _, err := ca.SignLeafCert("api.openai.com"); err == nil {
		t.Fatal("CA 未初始化时应返回错误")
	}
}

// TestSignLeafCertUnsignable 覆盖拒绝签发分支。
func TestSignLeafCertUnsignable(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	if _, err := ca.SignLeafCert("evil.example.com"); err == nil {
		t.Fatal("不可签发域名应返回错误")
	}
}

// TestSignLeafCertCacheEvictionExpired 覆盖缓存达上限时先清理过期项的分支。
func TestSignLeafCertCacheEvictionExpired(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	ca.SetDomainPolicy(func(string) bool { return true })

	// 填满缓存，全部为已过期条目
	ca.cacheMu.Lock()
	for i := 0; i < maxLeafCache; i++ {
		ca.cache[fmt.Sprintf("expired-%d.example.com", i)] = &cachedCert{exp: time.Now().Add(-time.Hour)}
	}
	ca.cacheMu.Unlock()

	if _, err := ca.SignLeafCert("fresh.example.com"); err != nil {
		t.Fatalf("SignLeafCert: %v", err)
	}

	ca.cacheMu.RLock()
	n := len(ca.cache)
	_, ok := ca.cache["fresh.example.com"]
	ca.cacheMu.RUnlock()
	if n != 1 || !ok {
		t.Fatalf("过期条目应被清理后仅保留新条目，实际 len=%d", n)
	}
}

// TestSignLeafCertCacheEvictionArbitrary 覆盖缓存达上限且无过期项时的任意淘汰分支。
func TestSignLeafCertCacheEvictionArbitrary(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	ca.SetDomainPolicy(func(string) bool { return true })

	ca.cacheMu.Lock()
	for i := 0; i < maxLeafCache; i++ {
		ca.cache[fmt.Sprintf("live-%d.example.com", i)] = &cachedCert{exp: time.Now().Add(time.Hour)}
	}
	ca.cacheMu.Unlock()

	if _, err := ca.SignLeafCert("another.example.com"); err != nil {
		t.Fatalf("SignLeafCert: %v", err)
	}

	ca.cacheMu.RLock()
	n := len(ca.cache)
	_, ok := ca.cache["another.example.com"]
	ca.cacheMu.RUnlock()
	if n != maxLeafCache || !ok {
		t.Fatalf("无过期项时应淘汰任意一项后保持上限，实际 len=%d", n)
	}
}

// TestGetCertificateNilAndRefused 覆盖 GetCertificate 的 nil/空 SNI 与拒绝分支。
func TestGetCertificateNilAndRefused(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	if _, err := ca.GetCertificate(nil); err == nil {
		t.Error("hello 为 nil 时应返回错误")
	}
	if _, err := ca.GetCertificate(&tls.ClientHelloInfo{ServerName: "evil.example.com"}); err == nil {
		t.Error("不可签发域名应返回错误")
	}
}

// TestLoadFromDiskErrors 覆盖 loadFromDisk 的各错误分支。
func TestLoadFromDiskErrors(t *testing.T) {
	// 先生成一个合法的 CA，取出合法 PEM 作为参照
	valid, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := valid.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	validCertPEM, err := os.ReadFile(valid.certPath)
	if err != nil {
		t.Fatalf("read valid cert: %v", err)
	}
	validKeyPEM, err := os.ReadFile(valid.keyPath)
	if err != nil {
		t.Fatalf("read valid key: %v", err)
	}

	newCA := func(dir string) *CertificateAuthority {
		return &CertificateAuthority{
			certPath: filepath.Join(dir, "ca.pem"),
			keyPath:  filepath.Join(dir, "ca-key.pem"),
			cache:    map[string]*cachedCert{},
		}
	}

	writeFile := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	t.Run("cert missing", func(t *testing.T) {
		ca := newCA(t.TempDir())
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("缺少证书文件应报错")
		}
	})

	t.Run("key missing", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, validCertPEM)
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("缺少私钥文件应报错")
		}
	})

	t.Run("bad cert pem", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, []byte("not a pem"))
		writeFile(t, ca.keyPath, validKeyPEM)
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("非法证书 PEM 应报错")
		}
	})

	t.Run("bad cert der", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("garbage")}))
		writeFile(t, ca.keyPath, validKeyPEM)
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("非法证书 DER 应报错")
		}
	})

	t.Run("bad key pem", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, validCertPEM)
		writeFile(t, ca.keyPath, []byte("not a pem"))
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("非法私钥 PEM 应报错")
		}
	})

	t.Run("bad key der", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, validCertPEM)
		writeFile(t, ca.keyPath, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("garbage")}))
		if err := ca.loadFromDisk(); err == nil {
			t.Fatal("非法私钥 DER 应报错")
		}
	})

	t.Run("valid", func(t *testing.T) {
		ca := newCA(t.TempDir())
		writeFile(t, ca.certPath, validCertPEM)
		writeFile(t, ca.keyPath, validKeyPEM)
		if err := ca.loadFromDisk(); err != nil {
			t.Fatalf("合法文件加载应成功: %v", err)
		}
		if ca.caCert == nil || ca.caKey == nil {
			t.Fatal("加载后证书与私钥不应为 nil")
		}
	})
}

// TestGenerateAndSaveWriteErrors 覆盖 generateAndSave 的写文件失败分支。
func TestGenerateAndSaveWriteErrors(t *testing.T) {
	dir := t.TempDir()
	// 用一个普通文件作为目录前缀，使其下的写入失败
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	t.Run("cert write fails", func(t *testing.T) {
		ca := &CertificateAuthority{
			certPath: filepath.Join(blocker, "ca.pem"),
			keyPath:  filepath.Join(dir, "ca-key.pem"),
			cache:    map[string]*cachedCert{},
		}
		if err := ca.generateAndSave(); err == nil {
			t.Fatal("写证书失败应返回错误")
		}
	})

	t.Run("key write fails", func(t *testing.T) {
		ca := &CertificateAuthority{
			certPath: filepath.Join(dir, "ca.pem"),
			keyPath:  filepath.Join(blocker, "ca-key.pem"),
			cache:    map[string]*cachedCert{},
		}
		if err := ca.generateAndSave(); err == nil {
			t.Fatal("写私钥失败应返回错误")
		}
	})
}

// TestSetDomainPolicyAllows 覆盖 SetDomainPolicy 生效路径。
func TestSetDomainPolicyAllows(t *testing.T) {
	ca, err := NewCA(t.TempDir())
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	if err := ca.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA: %v", err)
	}
	ca.SetDomainPolicy(func(d string) bool { return d == "custom.example.com" })
	if !ca.isSignableDomain("custom.example.com") {
		t.Error("自定义策略应允许该域名")
	}
	if ca.isSignableDomain("other.example.com") {
		t.Error("自定义策略应拒绝其他域名")
	}
	// nil 策略恢复默认：支持的 target 域名可签发
	ca.SetDomainPolicy(nil)
	if !ca.isSignableDomain("api.openai.com") {
		t.Error("默认策略应允许内置域名")
	}
}

// TestIsSignableDomainRejects 覆盖 isSignableDomain 的本地/非法域名拒绝分支。
func TestIsSignableDomainRejects(t *testing.T) {
	ca := &CertificateAuthority{}
	for _, d := range []string{"", "127.0.0.1", "::1", "localhost", "foo.local", "bar.internal"} {
		if ca.isSignableDomain(d) {
			t.Errorf("域名 %q 应被拒绝签发", d)
		}
	}
}
