package providers

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// newTokenServer 启动一个返回固定令牌的 token 端点，并统计调用次数。
func newTokenServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","refresh_token":"rt-2","expires_in":3600,"token_type":"Bearer"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// P2-6：配置了订阅账户时优先使用 OAuth 令牌，且缓存有效时不再重复打 token 端点。
func TestResolveCredentialsPrefersOAuth(t *testing.T) {
	srv, calls := newTokenServer(t)
	refresher := NewOAuthTokenRefresher(time.Minute)

	cfg := SubscriptionCredentials{
		ChannelID:      "ch-1",
		RefreshToken:   "rt-1",
		ClientID:       "cid",
		ClientSecret:   "sec",
		TokenURL:       srv.URL,
		APIKeyFallback: "sk-local",
	}
	credential, mode, err := refresher.ResolveCredentials(cfg)
	if err != nil {
		t.Fatalf("ResolveCredentials error: %v", err)
	}
	if credential != "at-1" || mode != CredentialModeOAuth {
		t.Fatalf("credential/mode = %q/%q, want at-1/oauth", credential, mode)
	}

	// 第二次应命中缓存，不再请求 token 端点。
	if _, _, err := refresher.ResolveCredentials(cfg); err != nil {
		t.Fatalf("second ResolveCredentials error: %v", err)
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("token endpoint called %d times, want 1", got)
	}
}

// P2-6：刷新失败但配置了 API Key 时应降级，而不是整条链路失败。
func TestResolveCredentialsFallsBackToAPIKey(t *testing.T) {
	srv, _ := newTokenServer(t)
	srv.Close() // 端点不可达，模拟刷新失败

	refresher := NewOAuthTokenRefresher(time.Minute)
	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{
		ChannelID:      "ch-1",
		RefreshToken:   "rt-1",
		TokenURL:       srv.URL,
		APIKeyFallback: "sk-local",
	})
	if err != nil {
		t.Fatalf("ResolveCredentials error: %v", err)
	}
	if credential != "sk-local" || mode != CredentialModeAPIKey {
		t.Fatalf("credential/mode = %q/%q, want sk-local/api_key", credential, mode)
	}
}

// P2-6：刷新失败且没有可降级 API Key 时必须明确报错（不能静默发出无认证请求）。
func TestResolveCredentialsExplicitErrorWithoutFallback(t *testing.T) {
	srv, _ := newTokenServer(t)
	srv.Close()

	refresher := NewOAuthTokenRefresher(time.Minute)
	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{
		ChannelID:    "ch-1",
		RefreshToken: "rt-1",
		TokenURL:     srv.URL,
	})
	if err == nil {
		t.Fatal("expected error when refresh fails without api key fallback")
	}
	if credential != "" || mode != CredentialModeOAuth {
		t.Fatalf("credential/mode = %q/%q, want empty/oauth", credential, mode)
	}
}

// P2-6：未配置 OAuth 时按 API Key / none 返回。
func TestResolveCredentialsWithoutOAuth(t *testing.T) {
	refresher := NewOAuthTokenRefresher(time.Minute)

	credential, mode, err := refresher.ResolveCredentials(SubscriptionCredentials{ChannelID: "ch-1", APIKeyFallback: "sk"})
	if err != nil || credential != "sk" || mode != CredentialModeAPIKey {
		t.Fatalf("api key path = %q/%q/%v", credential, mode, err)
	}

	credential, mode, err = refresher.ResolveCredentials(SubscriptionCredentials{ChannelID: "ch-2"})
	if err != nil || credential != "" || mode != CredentialModeNone {
		t.Fatalf("none path = %q/%q/%v", credential, mode, err)
	}
}

// P2-6：状态快照记录刷新时间与错误摘要，且不泄露令牌明文。
func TestRefreshNowAndStatus(t *testing.T) {
	srv, _ := newTokenServer(t)
	refresher := NewOAuthTokenRefresher(time.Minute)

	if _, err := refresher.RefreshNow("ch-1", "rt-1", "cid", "sec", srv.URL); err != nil {
		t.Fatalf("RefreshNow error: %v", err)
	}
	status := refresher.Status("ch-1")
	if !status.Cached || status.LastRefreshAt == nil || status.LastError != "" {
		t.Fatalf("unexpected status after success: %+v", status)
	}
	if status.ExpiresAt == nil || status.ExpiresInSec <= 0 {
		t.Fatalf("expiry not reported: %+v", status)
	}

	closed, _ := newTokenServer(t)
	closed.Close()
	if _, err := refresher.RefreshNow("ch-2", "rt-1", "cid", "sec", closed.URL); err == nil {
		t.Fatal("expected RefreshNow error against closed endpoint")
	}
	failed := refresher.Status("ch-2")
	if failed.LastError == "" || failed.LastAttemptAt == nil {
		t.Fatalf("failure not recorded: %+v", failed)
	}

	if _, err := refresher.RefreshNow("ch-3", "", "", "", ""); err == nil {
		t.Fatal("expected error when refresh config is incomplete")
	}
}
