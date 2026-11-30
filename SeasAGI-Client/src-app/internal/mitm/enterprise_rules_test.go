package mitm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// resetEnterpriseRules 在每个用例结束后清空内存中的企业规则，避免污染其他测试。
func resetEnterpriseRules(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { setEnterpriseRules(nil) })
}

// TestFetchRoutingRulesNotConfigured 覆盖未配置 ENTERPRISE_API_BASE_URL 的分支。
func TestFetchRoutingRulesNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("未配置时应直接返回 nil，实际 %v", err)
	}
}

// TestFetchRoutingRulesSuccess 覆盖成功拉取并写缓存的路径。
func TestFetchRoutingRulesSuccess(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []config.MITMRoutingRule{{ID: "r1", Action: "model"}},
		})
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), "tok-123"); err != nil {
		t.Fatalf("FetchRoutingRulesFromEnterprise: %v", err)
	}
	if gotAuth != "Bearer tok-123" {
		t.Errorf("Authorization = %q, want Bearer tok-123", gotAuth)
	}

	rules := EnterpriseRoutingRules()
	if len(rules) != 1 || rules[0].ID != "r1" {
		t.Fatalf("企业规则 = %+v, want 1 条 id=r1", rules)
	}
	if rules[0].Source != config.MITMRuleSourceEnterprise {
		t.Errorf("Source = %q, want %q", rules[0].Source, config.MITMRuleSourceEnterprise)
	}

	// 缓存文件应已写入
	cached := loadCachedRoutingRules()
	if len(cached) != 1 || cached[0].ID != "r1" {
		t.Fatalf("缓存 = %+v, want 1 条 id=r1", cached)
	}
}

// TestFetchRoutingRulesNilContext 覆盖 ctx 为 nil 时回退到 Background。
func TestFetchRoutingRulesNilContext(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(nil, ""); err != nil {
		t.Fatalf("nil ctx 应可正常拉取，实际 %v", err)
	}
}

// TestFetchRoutingRulesServerError 覆盖服务端 5xx 且无缓存时返回错误。
func TestFetchRoutingRulesServerError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("5xx 且无缓存时应返回错误")
	}
}

// TestFetchRoutingRulesServerErrorFallsBackToCache 覆盖 5xx 时回退到本地缓存。
func TestFetchRoutingRulesServerErrorFallsBackToCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	saveCachedRoutingRules([]config.MITMRoutingRule{{ID: "cached", Action: "model"}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("5xx 有缓存时应回退成功，实际 %v", err)
	}
	rules := EnterpriseRoutingRules()
	if len(rules) != 1 || rules[0].ID != "cached" {
		t.Fatalf("应使用缓存规则，实际 %+v", rules)
	}
}

// TestFetchRoutingRulesNetworkErrorFallsBackToCache 覆盖网络错误回退缓存。
func TestFetchRoutingRulesNetworkErrorFallsBackToCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	saveCachedRoutingRules([]config.MITMRoutingRule{{ID: "cached-net", Action: "model"}})

	// 启动后立即关闭，制造连接错误
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("网络错误有缓存时应回退成功，实际 %v", err)
	}
	if rules := EnterpriseRoutingRules(); len(rules) != 1 || rules[0].ID != "cached-net" {
		t.Fatalf("应使用缓存规则，实际 %+v", rules)
	}
}

// TestFetchRoutingRulesNetworkErrorNoCache 覆盖网络错误且无缓存。
func TestFetchRoutingRulesNetworkErrorNoCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("网络错误且无缓存时应返回错误")
	}
}

// TestFetchRoutingRulesDecodeError 覆盖响应体解码失败。
func TestFetchRoutingRulesDecodeError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("解码失败应返回错误")
	}
}

// TestEnterpriseRoutingRulesEmpty 覆盖空规则返回 nil。
func TestEnterpriseRoutingRulesEmpty(t *testing.T) {
	resetEnterpriseRules(t)
	if got := EnterpriseRoutingRules(); got != nil {
		t.Fatalf("空规则时应返回 nil，实际 %v", got)
	}
}

// TestRoutingCachePathAndLoad 覆盖 getRoutingCachePath 与 loadCachedRoutingRules 的异常分支。
func TestRoutingCachePathAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := home + "/.seasagi/" + mitmRoutingCacheFile
	if got := getRoutingCachePath(); got != want {
		t.Fatalf("getRoutingCachePath = %q, want %q", got, want)
	}
	// 文件不存在 → nil
	if cached := loadCachedRoutingRules(); cached != nil {
		t.Fatalf("缓存不存在时应返回 nil，实际 %v", cached)
	}
	// 非法 JSON → nil
	if err := os.MkdirAll(home+"/.seasagi", 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(getRoutingCachePath(), []byte("broken"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if cached := loadCachedRoutingRules(); cached != nil {
		t.Fatalf("非法 JSON 应返回 nil，实际 %v", cached)
	}
}

// TestStartEnterpriseRulesRefresherNotConfigured 覆盖未配置时直接返回。
func TestStartEnterpriseRulesRefresherNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	StartEnterpriseRulesRefresher(context.Background(), func() string { return "" })
}

// TestGetRoutingCachePathHomeUnset 覆盖 HOME 未设置时 getRoutingCachePath 的回退分支。
func TestGetRoutingCachePathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	if got := getRoutingCachePath(); got != mitmRoutingCacheFile {
		t.Fatalf("HOME 未设置时应回退为 %q，实际 %q", mitmRoutingCacheFile, got)
	}
}

// TestStartEnterpriseRulesRefresherFetches 覆盖已配置时立即拉取一次。
func TestStartEnterpriseRulesRefresherFetches(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []config.MITMRoutingRule{{ID: "bg", Action: "model"}},
		})
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	StartEnterpriseRulesRefresher(ctx, func() string { return "tok" })

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rules := EnterpriseRoutingRules(); len(rules) == 1 && rules[0].ID == "bg" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("后台刷新应至少拉取一次企业规则")
}

// TestStartEnterpriseRulesRefresherNilTokenFnAndError 覆盖 tokenFn 为 nil 且拉取失败的日志分支。
func TestStartEnterpriseRulesRefresherNilTokenFnAndError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())

	// 服务端返回 5xx 且无缓存，触发 refresh 内的错误日志
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	// tokenFn 为 nil，覆盖 refresh 中的空 token 分支
	StartEnterpriseRulesRefresher(ctx, nil)
	time.Sleep(100 * time.Millisecond)
	cancel()
}
