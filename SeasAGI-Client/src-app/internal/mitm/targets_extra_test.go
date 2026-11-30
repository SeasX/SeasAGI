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

// resetDynamicTargets 在用例结束后清空动态目标，避免污染其他测试。
func resetDynamicTargets(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { setDynamicTargets(nil) })
}

// setupTargetsCacheHome 设置独立的 HOME 并预创建 .seasagi 目录（saveCachedTargets 不会自动创建目录）。
func setupTargetsCacheHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".seasagi"), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
}

// TestFetchTargetsNotConfigured 覆盖未配置 ENTERPRISE_API_BASE_URL 的分支。
func TestFetchTargetsNotConfigured(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	if err := FetchTargetsFromEnterprise(context.Background(), ""); err != nil {
		t.Fatalf("未配置时应直接返回 nil，实际 %v", err)
	}
}

// TestFetchTargetsSuccess 覆盖成功拉取并写缓存的路径。
func TestFetchTargetsSuccess(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())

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

// TestFetchTargetsNilContext 覆盖 ctx 为 nil 时回退 Background。
func TestFetchTargetsNilContext(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(nil, ""); err != nil {
		t.Fatalf("nil ctx 应可正常拉取，实际 %v", err)
	}
}

// TestFetchTargetsServerErrorNoCache 覆盖 5xx 且无缓存。
func TestFetchTargetsServerErrorNoCache(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("5xx 且无缓存时应返回错误")
	}
}

// TestFetchTargetsServerErrorFallsBackToCache 覆盖 5xx 回退缓存。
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

// TestFetchTargetsNetworkErrorFallsBackToCache 覆盖网络错误回退缓存。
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

// TestFetchTargetsNetworkErrorNoCache 覆盖网络错误且无缓存。
func TestFetchTargetsNetworkErrorNoCache(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", url)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("网络错误且无缓存时应返回错误")
	}
}

// TestFetchTargetsDecodeError 覆盖响应体解码失败。
func TestFetchTargetsDecodeError(t *testing.T) {
	resetDynamicTargets(t)
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", srv.URL)

	if err := FetchTargetsFromEnterprise(context.Background(), ""); err == nil {
		t.Fatal("解码失败应返回错误")
	}
}

// TestMergedTargetsWithDynamic 覆盖 MergedTargets 的动态覆盖与新增分支。
func TestMergedTargetsWithDynamic(t *testing.T) {
	resetDynamicTargets(t)

	// 无动态目标 → 返回本地预设
	base := MergedTargets()
	if len(base) != len(AllTargets) {
		t.Fatalf("无动态目标时应返回 AllTargets，实际 %d", len(base))
	}

	// 动态目标覆盖同 ID 的本地目标，并新增一个目标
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

// TestTargetsCachePathAndLoad 覆盖 getCachePath 与 loadCachedTargets 异常分支。
func TestTargetsCachePathAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := home + "/.seasagi/" + mitmCacheFile
	if got := getCachePath(); got != want {
		t.Fatalf("getCachePath = %q, want %q", got, want)
	}
	// 文件不存在 → nil
	if cached := loadCachedTargets(); cached != nil {
		t.Fatalf("缓存不存在时应返回 nil，实际 %v", cached)
	}
	// 非法 JSON → nil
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

// TestGetCachePathHomeUnset 覆盖 HOME 未设置时 getCachePath 的回退分支。
func TestGetCachePathHomeUnset(t *testing.T) {
	t.Setenv("HOME", "")
	if got := getCachePath(); got != mitmCacheFile {
		t.Fatalf("HOME 未设置时应回退为 %q，实际 %q", mitmCacheFile, got)
	}
}

// TestSaveAndLoadCachedTargetsRoundTrip 覆盖 saveCachedTargets/loadCachedTargets 正常往返。
func TestSaveAndLoadCachedTargetsRoundTrip(t *testing.T) {
	setupTargetsCacheHome(t)
	in := []TargetDescriptor{{ID: "rt", Name: "RT", Hosts: []string{"api.rt.dev"}, Port: 443}}
	saveCachedTargets(in)
	out := loadCachedTargets()
	if len(out) != 1 || out[0].ID != "rt" {
		t.Fatalf("往返结果 = %+v, want 1 条 id=rt", out)
	}
}
