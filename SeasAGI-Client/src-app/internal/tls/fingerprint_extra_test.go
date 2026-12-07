package tls

import (
	"net/http"
	"testing"
	"time"
)

// TestFingerprintSetProxyAndClient covers the proxy resolution branch of SetProxy + NewHTTPClient.
func TestFingerprintSetProxyAndClient(t *testing.T) {
	mgr := NewFingerprintManager(Chrome124)
	mgr.SetProxy("http://127.0.0.1:8080")
	if mgr.proxyURL != "http://127.0.0.1:8080" {
		t.Fatalf("proxyURL 未设置，实际 %q", mgr.proxyURL)
	}

	client, err := mgr.NewHTTPClient(5 * time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("Transport 应为 *http.Transport")
	}
	if tr.Proxy == nil {
		t.Fatal("合法代理地址应配置 Transport.Proxy")
	}
}

// TestFingerprintNewHTTPClientInvalidProxy covers the branch that skips configuration when proxy address parsing fails.
func TestFingerprintNewHTTPClientInvalidProxy(t *testing.T) {
	mgr := NewFingerprintManager(Firefox120)
	mgr.SetProxy("://bad-url")

	client, err := mgr.NewHTTPClient(5 * time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	tr := client.Transport.(*http.Transport)
	if tr.Proxy != nil {
		t.Fatal("非法代理地址不应配置 Transport.Proxy")
	}
}

// TestFingerprintRecordSuccessAndBreakerState covers RecordSuccess / BreakerState.
func TestFingerprintRecordSuccessAndBreakerState(t *testing.T) {
	mgr := NewFingerprintManager(Chrome124)
	if got := mgr.BreakerState(); got != "closed" {
		t.Fatalf("初始断路器状态应为 closed，实际 %q", got)
	}

	for i := 0; i < 3; i++ {
		mgr.RecordFailure()
	}
	if got := mgr.BreakerState(); got == "closed" {
		t.Fatalf("3 次失败后断路器应打开，实际 %q", got)
	}

	mgr.RecordSuccess()
	if got := mgr.BreakerState(); got != "closed" {
		t.Fatalf("成功后断路器应关闭，实际 %q", got)
	}
}
