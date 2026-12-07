package mitm

import (
	"context"
	"testing"
	"time"
)

// TestManagerGetRulesAndAccessors covers GetRules / SetInterceptNotifier / SetAccessToken / GetRecentIntercepts.
func TestManagerGetRulesAndAccessors(t *testing.T) {
	mgr := setupTestManager(t)

	rules := mgr.GetRules()
	if len(rules) == 0 {
		t.Fatal("GetRules 应返回非空列表")
	}

	mgr.SetInterceptNotifier(func(target, host string) {})
	mgr.SetAccessToken("token-abc")
	if recent := mgr.GetRecentIntercepts(5); recent == nil {
		// It is allowed for Recent to return an empty (non-nil) slice when there are no records; here we only ensure it does not panic
		_ = recent
	}
}

// TestManagerGetRecentInterceptsNilLogger covers the branch where interceptLog is nil.
func TestManagerGetRecentInterceptsNilLogger(t *testing.T) {
	mgr := &Manager{}
	if got := mgr.GetRecentIntercepts(5); got != nil {
		t.Fatalf("interceptLog 为 nil 时应返回 nil，实际 %v", got)
	}
}

// TestManagerCertPoolAndCACert covers the normal and nil branches of CertPool / CACert.
func TestManagerCertPoolAndCACert(t *testing.T) {
	// ca is nil
	nilCA := &Manager{}
	if nilCA.CertPool() != nil {
		t.Error("ca 为 nil 时 CertPool 应返回 nil")
	}
	if nilCA.CACert() != nil {
		t.Error("ca 为 nil 时 CACert 应返回 nil")
	}

	// Normal path: call Start first to ensure the CA is generated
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

// TestManagerIsOwnProxyAddr covers all branches of isOwnProxyAddr.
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

// TestManagerAddRemoveRulePersistError covers the persistence failure branches of AddRule/RemoveRule.
func TestManagerAddRemoveRulePersistError(t *testing.T) {
	mgr := setupTestManager(t)
	// Point the persistence path at a directory to make Save fail
	mgr.rules.SetStorePath(t.TempDir())

	if err := mgr.AddRule("api.persist-error.com"); err == nil {
		t.Error("AddRule 持久化失败时应返回错误")
	}
	if err := mgr.RemoveRule("api.persist-error.com"); err == nil {
		t.Error("RemoveRule 持久化失败时应返回错误")
	}
}

// TestManagerRollbackSystemProxy directly covers rollback's system_proxy branch.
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
