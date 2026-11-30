package mitm

import (
	"context"
	"testing"
	"time"
)

// TestManagerGetRulesAndAccessors 覆盖 GetRules / SetInterceptNotifier / SetAccessToken / GetRecentIntercepts。
func TestManagerGetRulesAndAccessors(t *testing.T) {
	mgr := setupTestManager(t)

	rules := mgr.GetRules()
	if len(rules) == 0 {
		t.Fatal("GetRules 应返回非空列表")
	}

	mgr.SetInterceptNotifier(func(target, host string) {})
	mgr.SetAccessToken("token-abc")
	if recent := mgr.GetRecentIntercepts(5); recent == nil {
		// Recent 在无记录时返回空切片（非 nil）是允许的；此处仅确保不 panic
		_ = recent
	}
}

// TestManagerGetRecentInterceptsNilLogger 覆盖 interceptLog 为 nil 的分支。
func TestManagerGetRecentInterceptsNilLogger(t *testing.T) {
	mgr := &Manager{}
	if got := mgr.GetRecentIntercepts(5); got != nil {
		t.Fatalf("interceptLog 为 nil 时应返回 nil，实际 %v", got)
	}
}

// TestManagerCertPoolAndCACert 覆盖 CertPool / CACert 正常与 nil 分支。
func TestManagerCertPoolAndCACert(t *testing.T) {
	// ca 为 nil
	nilCA := &Manager{}
	if nilCA.CertPool() != nil {
		t.Error("ca 为 nil 时 CertPool 应返回 nil")
	}
	if nilCA.CACert() != nil {
		t.Error("ca 为 nil 时 CACert 应返回 nil")
	}

	// 正常路径：先 Start 保证 CA 已生成
	mgr := setupTestManager(t)
	if err := mgr.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mgr.Stop() }()
	time.Sleep(30 * time.Millisecond)

	if mgr.CertPool() == nil {
		t.Error("运行后 CertPool 不应为 nil")
	}
	if mgr.CACert() == nil {
		t.Error("运行后 CACert 不应为 nil")
	}
}

// TestManagerIsOwnProxyAddr 覆盖 isOwnProxyAddr 的所有分支。
func TestManagerIsOwnProxyAddr(t *testing.T) {
	cases := []struct {
		name      string
		proxyAddr string
		current   string
		want      bool
	}{
		{"空地址", "127.0.0.1:8080", "", false},
		{"当前地址解析失败", "127.0.0.1:8080", "no-port", false},
		{"自身地址解析失败", "no-port", "127.0.0.1:8080", false},
		{"端口不一致", "127.0.0.1:8080", "127.0.0.1:9999", false},
		{"loopback 127", "127.0.0.1:8080", "127.0.0.1:8080", true},
		{"localhost", "127.0.0.1:8080", "localhost:8080", true},
		{"IPv6 loopback", "127.0.0.1:8080", "[::1]:8080", true},
		{"空主机", "127.0.0.1:8080", ":8080", true},
		{"非 loopback", "127.0.0.1:8080", "10.0.0.1:8080", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &Manager{proxyAddr: c.proxyAddr}
			if got := m.isOwnProxyAddr(c.current); got != c.want {
				t.Fatalf("isOwnProxyAddr(%q) = %v, want %v", c.current, got, c.want)
			}
		})
	}
}

// TestManagerAddRemoveRulePersistError 覆盖 AddRule/RemoveRule 持久化失败分支。
func TestManagerAddRemoveRulePersistError(t *testing.T) {
	mgr := setupTestManager(t)
	// 把持久化路径指向一个目录，令 Save 失败
	mgr.rules.SetStorePath(t.TempDir())

	if err := mgr.AddRule("api.persist-error.com"); err == nil {
		t.Error("AddRule 持久化失败时应返回错误")
	}
	if err := mgr.RemoveRule("api.persist-error.com"); err == nil {
		t.Error("RemoveRule 持久化失败时应返回错误")
	}
}

// TestManagerRollbackSystemProxy 直接覆盖 rollback 的 system_proxy 分支。
func TestManagerRollbackSystemProxy(t *testing.T) {
	sps := &mockSystemProxySetter{active: true, addr: "127.0.0.1:8080"}
	mgr := &Manager{sysProxy: sps, status: Status{SystemProxy: true, SystemProxyOwned: true}}

	mgr.rollback([]string{"system_proxy"})

	active, _ := sps.IsActive()
	if active {
		t.Error("rollback system_proxy 应清除系统代理")
	}
	if mgr.status.SystemProxy {
		t.Error("rollback system_proxy 应将 SystemProxy 置为 false")
	}
}
