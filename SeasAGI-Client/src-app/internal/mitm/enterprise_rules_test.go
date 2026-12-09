package mitm

import (
	"context"
	"encoding/json"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

// resetEnterpriseRules clears the in-memory enterprise rules after each test case to avoid polluting other tests.
func resetEnterpriseRules(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { setEnterpriseRules(nil) })
}

// TestFetchRoutingRulesNotConfigured covers the branch where ENTERPRISE_API_BASE_URL is not configured.
func TestFetchRoutingRulesNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("未配置时应直接返回 nil，实际 %v", err)
	}
}

// TestFetchRoutingRulesSuccess covers the path of fetching successfully and writing the cache.
func TestFetchRoutingRulesSuccess(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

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

	// The cache file should already be written
	cached := loadCachedRoutingRules()
	if len(cached) != 1 || cached[0].ID != "r1" {
		t.Fatalf("缓存 = %+v, want 1 条 id=r1", cached)
	}
}

// TestFetchRoutingRulesNilContext covers falling back to Background when ctx is nil.
func TestFetchRoutingRulesNilContext(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(nil, ""); err != nil {
		t.Fatalf("nil ctx 应可正常拉取，实际 %v", err)
	}
}

// TestFetchRoutingRulesServerError covers returning an error when the server responds 5xx and there is no cache.
func TestFetchRoutingRulesServerError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("5xx 且无缓存时应返回错误")
	}
}

// TestFetchRoutingRulesServerErrorFallsBackToCache covers falling back to the local cache on 5xx.
func TestFetchRoutingRulesServerErrorFallsBackToCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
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

// TestFetchRoutingRulesNetworkErrorFallsBackToCache covers falling back to the cache on a network error.
func TestFetchRoutingRulesNetworkErrorFallsBackToCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	saveCachedRoutingRules([]config.MITMRoutingRule{{ID: "cached-net", Action: "model"}})

	// Close immediately after startup to create a connection error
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

// TestFetchRoutingRulesNetworkErrorNoCache covers a network error with no cache.
func TestFetchRoutingRulesNetworkErrorNoCache(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("网络错误且无缓存时应返回错误")
	}
}

// TestFetchRoutingRulesDecodeError covers a response body decode failure.
func TestFetchRoutingRulesDecodeError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchRoutingRulesFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("解码失败应返回错误")
	}
}

// TestEnterpriseRoutingRulesEmpty covers returning nil for empty rules.
func TestEnterpriseRoutingRulesEmpty(t *testing.T) {
	resetEnterpriseRules(t)
	if got := EnterpriseRoutingRules(); got != nil {
		t.Fatalf("空规则时应返回 nil，实际 %v", got)
	}
}

// TestRoutingCachePathAndLoad covers the exceptional branches of getRoutingCachePath and loadCachedRoutingRules.
func TestRoutingCachePathAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(home, ".seasagi", mitmRoutingCacheFile)
	if got := getRoutingCachePath(); got != want {
		t.Fatalf("getRoutingCachePath = %q, want %q", got, want)
	}
	// File does not exist -> nil
	if cached := loadCachedRoutingRules(); cached != nil {
		t.Fatalf("缓存不存在时应返回 nil，实际 %v", cached)
	}
	// Invalid JSON -> nil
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

// TestStartEnterpriseRulesRefresherNotConfigured covers returning directly when not configured.
func TestStartEnterpriseRulesRefresherNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	StartEnterpriseRulesRefresher(context.Background(), func() string { return "" })
}

// TestGetRoutingCachePathHomeUnset covers getRoutingCachePath's fallback branch when HOME is unset.
func TestGetRoutingCachePathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	if got := getRoutingCachePath(); got != mitmRoutingCacheFile {
		t.Fatalf("HOME 未设置时应回退为 %q，实际 %q", mitmRoutingCacheFile, got)
	}
}

// TestStartEnterpriseRulesRefresherFetches covers fetching immediately once when configured.
func TestStartEnterpriseRulesRefresherFetches(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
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

// TestStartEnterpriseRulesRefresherNilTokenFnAndError covers the logging branch when tokenFn is nil and fetching fails.
func TestStartEnterpriseRulesRefresherNilTokenFnAndError(t *testing.T) {
	resetEnterpriseRules(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Cleanup(func() { _ = logging.Close() })

	// The server returns 5xx with no cache, triggering the error log inside refresh
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	// tokenFn is nil, covering the empty-token branch in refresh
	StartEnterpriseRulesRefresher(ctx, nil)
	time.Sleep(100 * time.Millisecond)
	cancel()
	// The failed refresh logs through the global logger, which opens the
	// client log file under the isolated HOME; close it so TempDir cleanup
	// can remove the directory on Windows.
	_ = logging.Close()
}
