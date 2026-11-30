package mitm

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestProxyNotifyNewIntercept 覆盖 SetInterceptNotifier 与 notifyNewIntercept 的各分支。
func TestProxyNotifyNewIntercept(t *testing.T) {
	p := NewProxy("127.0.0.1:0", nil, nil, "http://127.0.0.1:1", nil)

	// notifier 为 nil 时应安全返回
	p.notifyNewIntercept("api.zed.dev")

	var calls []string
	p.SetInterceptNotifier(func(target, host string) {
		calls = append(calls, target+"|"+host)
	})

	// 已知目标：key 使用 target.ID
	p.notifyNewIntercept("api.zed.dev")
	// 重复：不应再次回调
	p.notifyNewIntercept("api.zed.dev")
	// 未知主机：key 使用 host 本身
	p.notifyNewIntercept("unknown.example.com")
	p.notifyNewIntercept("unknown.example.com")

	want := []string{"zed|api.zed.dev", "unknown.example.com|unknown.example.com"}
	if len(calls) != len(want) {
		t.Fatalf("回调次数 = %d, want %d (%v)", len(calls), len(want), calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("第 %d 次回调 = %q, want %q", i, calls[i], want[i])
		}
	}
}

// TestProxyInterceptRequest 覆盖 interceptRequest 的转发成功路径。
func TestProxyInterceptRequest(t *testing.T) {
	var gotSource, gotHost, gotEndpoint, gotTarget string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSource = r.Header.Get("X-SeasAGI-MITM")
		gotHost = r.Header.Get("X-SeasAGI-MITM-Original-Host")
		gotEndpoint = r.Header.Get("X-SeasAGI-MITM-Endpoint")
		gotTarget = r.Header.Get("X-SeasAGI-MITM-Target")
		w.Header().Set("X-Gateway", "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("gw-body"))
	}))
	defer gateway.Close()

	logger := NewInterceptLogger(10)
	p := NewProxy("127.0.0.1:0", nil, nil, gateway.URL, logger)

	req := httptest.NewRequest(http.MethodPost, "http://api.zed.dev/v1/chat/completions", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	p.interceptRequest("api.zed.dev", rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); body != "gw-body" {
		t.Fatalf("响应体 = %q, want gw-body", body)
	}
	if gotSource != "1" {
		t.Errorf("X-SeasAGI-MITM 头 = %q, want 1", gotSource)
	}
	if gotHost != "api.zed.dev" {
		t.Errorf("原始主机头 = %q, want api.zed.dev", gotHost)
	}
	if gotEndpoint != "/v1/chat/completions" {
		t.Errorf("端点头 = %q, want /v1/chat/completions", gotEndpoint)
	}
	if gotTarget != "zed" {
		t.Errorf("目标头 = %q, want zed", gotTarget)
	}
	if entries := logger.Recent(5); len(entries) != 1 {
		t.Fatalf("应记录 1 条拦截日志，实际 %d", len(entries))
	}
}

// TestProxyInterceptRequestGatewayError 覆盖 gateway 不可达时的 502 分支。
func TestProxyInterceptRequestGatewayError(t *testing.T) {
	closedPort := freePort(t)
	logger := NewInterceptLogger(10)
	p := NewProxy("127.0.0.1:0", nil, nil, "http://127.0.0.1:"+strconv.Itoa(closedPort), logger)

	req := httptest.NewRequest(http.MethodGet, "http://api.zed.dev/v1/x", nil)
	rec := httptest.NewRecorder()
	p.interceptRequest("api.zed.dev", rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("状态码 = %d, want 502", rec.Code)
	}
	if entries := logger.Recent(5); len(entries) != 1 || entries[0].Status != http.StatusBadGateway {
		t.Fatalf("应记录一条 502 日志，实际 %+v", entries)
	}
}

// TestProxyHandleHTTPIntercept 覆盖 handleHTTP 命中规则走拦截的分支。
func TestProxyHandleHTTPIntercept(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("intercepted"))
	}))
	defer gateway.Close()

	rules := NewRules()
	rules.Add("api.zed.dev")
	p := NewProxy("127.0.0.1:0", nil, rules, gateway.URL, nil)

	req := httptest.NewRequest(http.MethodGet, "http://api.zed.dev/v1/models", nil)
	rec := httptest.NewRecorder()
	p.handleHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "intercepted" {
		t.Fatalf("响应体 = %q, want intercepted", rec.Body.String())
	}
}
