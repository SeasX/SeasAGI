package mitm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// resetDynamicTargets clears the dynamic targets after a test case to avoid polluting other tests.
func resetDynamicTargets(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { setDynamicTargets(nil) })
}

// setupTargetsCacheHome sets an isolated HOME and pre-creates the .seasagi directory (saveCachedTargets does not create it automatically).
func setupTargetsCacheHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	if err := os.MkdirAll(filepath.Join(home, ".seasagi"), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
}

// TestFetchTargetsNotConfigured covers the branch where ENTERPRISE_API_BASE_URL is not configured.
func TestFetchTargetsNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	if err := FetchTargetsFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("未配置时应直接返回 nil，实际 %v", err)
	}
}

// TestFetchTargetsSuccess covers the path of fetching successfully and writing the cache.
func TestFetchTargetsSuccess(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []TargetDescriptor{{ID: "custom", Name: "Custom", Hosts: []string{"api.custom.dev"}, Port: 443, Viability: "supported"}},
		})
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), "tok"); err != nil {
		t.Fatalf("FetchTargetsFromEnterprise: %v", err)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q, want Bearer tok", gotAuth)
	}
	if got := GetTargetByID("custom"); got == nil {
		t.Fatal("动态目标 custom 应可解析")
	}
}

// TestFetchTargetsNilContext covers falling back to Background when ctx is nil.
func TestFetchTargetsNilContext(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(nil, ""); err != nil {
		t.Fatalf("nil ctx 应可正常拉取，实际 %v", err)
	}
}

// TestFetchTargetsServerErrorNoCache covers a 5xx with no cache.
func TestFetchTargetsServerErrorNoCache(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("5xx 且无缓存时应返回错误")
	}
}

// TestFetchTargetsServerErrorFallsBackToCache covers falling back to the cache on 5xx.
func TestFetchTargetsServerErrorFallsBackToCache(t *testing.T) {
	resetDynamicTargets(t)
	setupTargetsCacheHome(t)
	saveCachedTargets([]TargetDescriptor{{ID: "cached", Name: "Cached", Hosts: []string{"api.cached.dev"}, Port: 443}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("5xx 有缓存时应回退成功，实际 %v", err)
	}
	if got := GetTargetByID("cached"); got == nil {
		t.Fatal("应使用缓存中的目标")
	}
}

// TestFetchTargetsNetworkErrorFallsBackToCache covers falling back to the cache on a network error.
func TestFetchTargetsNetworkErrorFallsBackToCache(t *testing.T) {
	resetDynamicTargets(t)
	setupTargetsCacheHome(t)
	saveCachedTargets([]TargetDescriptor{{ID: "cached-net", Name: "Cached", Hosts: []string{"api.cached-net.dev"}, Port: 443}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("网络错误有缓存时应回退成功，实际 %v", err)
	}
	if got := GetTargetByID("cached-net"); got == nil {
		t.Fatal("应使用缓存中的目标")
	}
}

// TestFetchTargetsNetworkErrorNoCache covers a network error with no cache.
func TestFetchTargetsNetworkErrorNoCache(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("网络错误且无缓存时应返回错误")
	}
}

// TestFetchTargetsDecodeError covers a response body decode failure.
func TestFetchTargetsDecodeError(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("解码失败应返回错误")
	}
}

// TestMergedTargetsWithDynamic covers MergedTargets' dynamic-override and add branches.
func TestMergedTargetsWithDynamic(t *testing.T) {
	resetDynamicTargets(t)

	// No dynamic targets -> return the local presets
	base := MergedTargets()
	if len(base) != len(AllTargets) {
		t.Fatalf("无动态目标时应返回 AllTargets，实际 %d", len(base))
	}

	// A dynamic target overrides the local target with the same ID and adds a new target
	setDynamicTargets([]TargetDescriptor{
		{ID: ZedTarget.ID, Name: "Zed Override", Hosts: []string{"api.zed.dev"}, Port: 443},
		{ID: "brand-new", Name: "Brand New", Hosts: []string{"api.brand-new.dev"}, Port: 443},
	})

	merged := MergedTargets()
	if len(merged) != len(AllTargets)+1 {
		t.Fatalf("合并后长度 = %d, want %d", len(merged), len(AllTargets)+1)
	}
	zed := GetTargetByID(ZedTarget.ID)
	if zed == nil || zed.Name != "Zed Override" {
		t.Fatalf("同 ID 动态目标应覆盖本地目标，实际 %+v", zed)
	}
	if GetTargetByID("brand-new") == nil {
		t.Fatal("动态新增目标应存在")
	}
}

// TestTargetsCachePathAndLoad covers the exceptional branches of getCachePath and loadCachedTargets.
func TestTargetsCachePathAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	want := filepath.Join(home, ".seasagi", mitmCacheFile)
	if got := getCachePath(); got != want {
		t.Fatalf("getCachePath = %q, want %q", got, want)
	}
	// File does not exist -> nil
	if cached := loadCachedTargets(); cached != nil {
		t.Fatalf("缓存不存在时应返回 nil，实际 %v", cached)
	}
	// Invalid JSON -> nil
	if err := os.MkdirAll(home+"/.seasagi", 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(getCachePath(), []byte("broken"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if cached := loadCachedTargets(); cached != nil {
		t.Fatalf("非法 JSON 应返回 nil，实际 %v", cached)
	}
}

// TestGetCachePathHomeUnset covers getCachePath's fallback branch when HOME is unset.
func TestGetCachePathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	if got := getCachePath(); got != mitmCacheFile {
		t.Fatalf("HOME 未设置时应回退为 %q，实际 %q", mitmCacheFile, got)
	}
}

// TestSaveAndLoadCachedTargetsRoundTrip covers the normal round trip of saveCachedTargets/loadCachedTargets.
func TestSaveAndLoadCachedTargetsRoundTrip(t *testing.T) {
	setupTargetsCacheHome(t)
	in := []TargetDescriptor{{ID: "rt", Name: "RT", Hosts: []string{"api.rt.dev"}, Port: 443}}
	saveCachedTargets(in)
	out := loadCachedTargets()
	if len(out) != 1 || out[0].ID != "rt" {
		t.Fatalf("往返结果 = %+v, want 1 条 id=rt", out)
	}
}
