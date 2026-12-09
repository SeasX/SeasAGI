package plugin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Helper utilities ---

// newFixedServer returns an httptest server that always replies with a fixed status code and body.
func newFixedServer(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fakeScheduler is the test implementation of PluginScheduler.
type fakeScheduler struct {
	id string
}

func (f *fakeScheduler) SelectChannel(model string, candidates []map[string]any) (string, int) {
	return f.id, 0
}

// fakeInterceptor is the test implementation of RequestInterceptor.
type fakeInterceptor struct {
	modify  bool
	headers map[string]string
	blocked bool
	err     error
	called  *bool
}

func (f *fakeInterceptor) Intercept(ctx *PluginContext, body map[string]any, channelID, model string) (map[string]any, map[string]string, bool, error) {
	if f.called != nil {
		*f.called = true
	}
	if f.err != nil {
		return nil, nil, false, f.err
	}
	var out map[string]any
	if f.modify {
		out = map[string]any{"modified": true}
	}
	return out, f.headers, f.blocked, nil
}

// --- SDK info ---

func TestSDKInfoValues(t *testing.T) {
	info := SDKInfo()
	if info["sdk_version"] != PluginSDKVersion {
		t.Fatalf("sdk_version 应为 %q，实际 %q", PluginSDKVersion, info["sdk_version"])
	}
	if info["hooks"] == "" {
		t.Fatal("hooks 描述不应为空")
	}
}

// --- Translation hook registry ---

func TestTranslationHookRegistryOrderAndPropagation(t *testing.T) {
	reg := NewTranslationHookRegistry()

	var order []string
	h2 := func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		order = append(order, "h2")
		body["h2"] = true
		return body, false, nil
	}
	h1 := func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		order = append(order, "h1")
		if body["h2"] != nil {
			t.Fatal("h1 应先于 h2 执行")
		}
		body["h1"] = true
		return body, false, nil
	}

	// Deliberately register high priority values first (executed later)
	reg.RegisterTranslationHook(HookTranslateRequest, "p2", h2, 20)
	reg.RegisterTranslationHook(HookTranslateRequest, "p1", h1, 10)

	out, handled, err := reg.EmitTranslationHook(HookTranslateRequest, map[string]any{"x": 1}, "openai", "anthropic")
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if handled {
		t.Fatal("不应标记为已处理")
	}
	if len(order) != 2 || order[0] != "h1" || order[1] != "h2" {
		t.Fatalf("执行顺序应为 h1→h2，实际 %v", order)
	}
	if out["h1"] != true || out["h2"] != true {
		t.Fatalf("body 应累积两个钩子的修改，实际 %v", out)
	}
}

func TestTranslationHookNilModifiedKeepsBody(t *testing.T) {
	reg := NewTranslationHookRegistry()
	reg.RegisterTranslationHook(HookNormalizeRequest, "p", func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		return nil, false, nil
	}, 0)

	body := map[string]any{"a": 1}
	out, handled, err := reg.EmitTranslationHook(HookNormalizeRequest, body, "a", "b")
	if err != nil || handled {
		t.Fatalf("不应返回错误或已处理：err=%v handled=%v", err, handled)
	}
	if out["a"] != 1 {
		t.Fatalf("返回 nil 修改时应保持原 body，实际 %v", out)
	}
}

func TestTranslationHookHandledStopsChain(t *testing.T) {
	reg := NewTranslationHookRegistry()
	secondCalled := false
	reg.RegisterTranslationHook(HookTranslateResponse, "p1", func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		return body, true, nil
	}, 1)
	reg.RegisterTranslationHook(HookTranslateResponse, "p2", func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		secondCalled = true
		return body, false, nil
	}, 2)

	_, handled, err := reg.EmitTranslationHook(HookTranslateResponse, map[string]any{}, "a", "b")
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if !handled {
		t.Fatal("应标记为已处理")
	}
	if secondCalled {
		t.Fatal("已处理后不应继续执行后续钩子")
	}
}

func TestTranslationHookErrorWrapped(t *testing.T) {
	reg := NewTranslationHookRegistry()
	reg.RegisterTranslationHook(HookTranslateRequest, "bad-plugin", func(body map[string]any, src, dst string) (map[string]any, bool, error) {
		return body, false, errors.New("boom")
	}, 1)

	_, handled, err := reg.EmitTranslationHook(HookTranslateRequest, map[string]any{}, "a", "b")
	if err == nil {
		t.Fatal("应返回错误")
	}
	if handled {
		t.Fatal("出错时不应标记为已处理")
	}
	if !strings.Contains(err.Error(), "bad-plugin") {
		t.Fatalf("错误信息应包含插件名，实际 %v", err)
	}
}

// --- Scheduler registry ---

func TestSchedulerRegistry(t *testing.T) {
	reg := NewSchedulerRegistry()
	if reg.GetScheduler() != nil {
		t.Fatal("空注册表应返回 nil")
	}

	sched := &fakeScheduler{id: "channel-1"}
	reg.RegisterScheduler("p1", sched)
	if got := reg.GetScheduler(); got != sched {
		t.Fatal("应返回已注册的调度器")
	}

	reg.UnregisterScheduler("p1")
	if reg.GetScheduler() != nil {
		t.Fatal("注销后应返回 nil")
	}
}

// --- Request interceptor registry ---

func TestInterceptorRegistryRun(t *testing.T) {
	reg := NewInterceptorRegistry()
	reg.RegisterInterceptor(&fakeInterceptor{modify: true, headers: map[string]string{"X-A": "1"}})
	reg.RegisterInterceptor(&fakeInterceptor{}) // returns nil body/headers, does not change state

	out, headers, blocked, err := reg.RunInterceptors(&PluginContext{}, map[string]any{"orig": true}, "c", "m")
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if blocked {
		t.Fatal("不应被阻塞")
	}
	if out["modified"] != true {
		t.Fatalf("body 应被修改，实际 %v", out)
	}
	if headers["X-A"] != "1" {
		t.Fatalf("应合并额外 header，实际 %v", headers)
	}
}

func TestInterceptorRegistryEmpty(t *testing.T) {
	reg := NewInterceptorRegistry()
	body := map[string]any{"orig": true}
	out, headers, blocked, err := reg.RunInterceptors(&PluginContext{}, body, "c", "m")
	if err != nil || blocked {
		t.Fatalf("空注册表不应报错或阻塞：err=%v blocked=%v", err, blocked)
	}
	if out["orig"] != true {
		t.Fatalf("应返回原 body，实际 %v", out)
	}
	if headers == nil {
		t.Fatal("应返回非 nil 的 headers map")
	}
}

func TestInterceptorRegistryBlockedStops(t *testing.T) {
	reg := NewInterceptorRegistry()
	secondCalled := false
	reg.RegisterInterceptor(&fakeInterceptor{blocked: true})
	reg.RegisterInterceptor(&fakeInterceptor{called: &secondCalled})

	_, _, blocked, err := reg.RunInterceptors(&PluginContext{}, map[string]any{}, "c", "m")
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if !blocked {
		t.Fatal("应返回已阻塞")
	}
	if secondCalled {
		t.Fatal("阻塞后不应执行后续拦截器")
	}
}

func TestInterceptorRegistryError(t *testing.T) {
	reg := NewInterceptorRegistry()
	reg.RegisterInterceptor(&fakeInterceptor{err: errors.New("boom")})

	_, _, blocked, err := reg.RunInterceptors(&PluginContext{}, map[string]any{}, "c", "m")
	if err == nil {
		t.Fatal("应返回错误")
	}
	if blocked {
		t.Fatal("出错时不应标记为阻塞")
	}
}

// --- Plugin repository: local install/uninstall ---

func TestPluginStoreInstallFromLocalAndUninstall(t *testing.T) {
	store := NewPluginStore(t.TempDir())

	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "plugin.json"), []byte(`{"name":"local-plugin","version":"2.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.InstallFromLocal(localDir); err != nil {
		t.Fatalf("本地安装应成功：%v", err)
	}
	p := store.GetInstalled("local-plugin")
	if p == nil {
		t.Fatal("应记录已安装插件")
	}
	if p.Source != PluginSourceLocal || p.InstallDir != localDir {
		t.Fatalf("来源/目录不匹配：%+v", p)
	}
	if len(store.ListInstalled()) != 1 {
		t.Fatalf("应有 1 个已安装插件，实际 %d", len(store.ListInstalled()))
	}

	// missing plugin.json
	if err := store.InstallFromLocal(t.TempDir()); err == nil {
		t.Fatal("缺少清单应报错")
	}

	// invalid JSON
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "plugin.json"), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.InstallFromLocal(badDir); err == nil {
		t.Fatal("非法 JSON 应报错")
	}

	// uninstall a non-existent plugin
	if err := store.Uninstall("nope"); err == nil {
		t.Fatal("卸载不存在插件应报错")
	}

	// uninstall a local plugin
	if err := store.Uninstall("local-plugin"); err != nil {
		t.Fatalf("卸载本地插件应成功：%v", err)
	}
	if store.GetInstalled("local-plugin") != nil {
		t.Fatal("卸载后不应再存在")
	}
}

// --- Plugin repository: default directory ---

func TestPluginStoreDefaultBaseDir(t *testing.T) {
	home := t.TempDir()
	old, existed := os.LookupEnv("HOME")
	oldProfile, profileExisted := os.LookupEnv("USERPROFILE")
	if err := os.Setenv("HOME", home); err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("USERPROFILE", home); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if existed {
			_ = os.Setenv("HOME", old)
		} else {
			_ = os.Unsetenv("HOME")
		}
		if profileExisted {
			_ = os.Setenv("USERPROFILE", oldProfile)
		} else {
			_ = os.Unsetenv("USERPROFILE")
		}
	}()

	store := NewPluginStore("")
	expected := filepath.Join(home, "Library", "Application Support", "SeasAGI", "plugins")
	if store.baseDir != expected {
		t.Fatalf("默认目录应为 %q，实际 %q", expected, store.baseDir)
	}
	info, err := os.Stat(store.baseDir)
	if err != nil {
		t.Fatalf("默认目录应被创建：%v", err)
	}
	if !info.IsDir() {
		t.Fatal("默认路径应为目录")
	}
}

// --- Plugin repository: GitHub install ---

func TestPluginStoreInstallFromGitHub(t *testing.T) {
	store := NewPluginStore(t.TempDir())
	srv := newFixedServer(t, `{"name":"gh-plugin","version":"1.0.0"}`, http.StatusOK)

	if err := store.InstallFromGitHub(srv.URL, ""); err != nil {
		t.Fatalf("GitHub 安装应成功：%v", err)
	}
	p := store.GetInstalled("gh-plugin")
	if p == nil {
		t.Fatal("应记录已安装插件")
	}
	if p.Source != PluginSourceGitHub || p.SourceURL != srv.URL {
		t.Fatalf("来源信息不匹配：%+v", p)
	}
	manifestPath := filepath.Join(p.InstallDir, "plugin.json")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("清单应被保存：%v", err)
	}

	installDir := p.InstallDir
	if err := store.Uninstall("gh-plugin"); err != nil {
		t.Fatalf("卸载 GitHub 插件应成功：%v", err)
	}
	if _, err := os.Stat(installDir); !os.IsNotExist(err) {
		t.Fatalf("卸载应删除安装目录，stat err=%v", err)
	}
}

func TestPluginStoreInstallFromGitHubVersionPath(t *testing.T) {
	store := NewPluginStore(t.TempDir())
	// A non-empty version goes to the else branch of defaultBranch
	srv := newFixedServer(t, `{"name":"gh-versioned","version":"1.0.0"}`, http.StatusOK)
	if err := store.InstallFromGitHub(srv.URL, "v1"); err != nil {
		t.Fatalf("按版本安装应成功：%v", err)
	}
	if store.GetInstalled("gh-versioned") == nil {
		t.Fatal("应记录已安装插件")
	}
}

func TestPluginStoreInstallFromGitHubErrors(t *testing.T) {
	store := NewPluginStore(t.TempDir())

	// non-200
	srv500 := newFixedServer(t, `{"name":"x"}`, http.StatusInternalServerError)
	if err := store.InstallFromGitHub(srv500.URL, ""); err == nil {
		t.Fatal("非 200 应报错")
	}

	// manifest parse failure
	srvBad := newFixedServer(t, `{invalid`, http.StatusOK)
	if err := store.InstallFromGitHub(srvBad.URL, ""); err == nil {
		t.Fatal("非法清单应报错")
	}

	// missing name
	srvNoName := newFixedServer(t, `{"version":"1.0.0"}`, http.StatusOK)
	if err := store.InstallFromGitHub(srvNoName.URL, ""); err == nil {
		t.Fatal("缺少名称应报错")
	}

	// invalid name (contains a path separator)
	srvBadName := newFixedServer(t, `{"name":"bad/name","version":"1.0.0"}`, http.StatusOK)
	if err := store.InstallFromGitHub(srvBadName.URL, ""); err == nil {
		t.Fatal("非法名称应报错")
	}

	// network error: points to a closed server
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	if err := store.InstallFromGitHub(closedURL, ""); err == nil {
		t.Fatal("网络错误应报错")
	}
}

// --- Plugin repository: check for updates ---

func TestPluginStoreCheckUpdate(t *testing.T) {
	store := NewPluginStore(t.TempDir())

	// not installed
	if _, _, err := store.CheckUpdate("missing"); err == nil {
		t.Fatal("未安装插件应报错")
	}

	// local source: do not check for updates
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "plugin.json"), []byte(`{"name":"local-up","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.InstallFromLocal(localDir); err != nil {
		t.Fatal(err)
	}
	if v, avail, err := store.CheckUpdate("local-up"); err != nil || avail || v != "" {
		t.Fatalf("本地插件不应检查更新：v=%q avail=%v err=%v", v, avail, err)
	}

	// install a GitHub plugin at 1.0.0
	installSrv := newFixedServer(t, `{"name":"gh-up","version":"1.0.0"}`, http.StatusOK)
	if err := store.InstallFromGitHub(installSrv.URL, ""); err != nil {
		t.Fatal(err)
	}
	p := store.GetInstalled("gh-up")

	// a new version exists
	newerSrv := newFixedServer(t, `{"name":"gh-up","version":"1.1.0"}`, http.StatusOK)
	p.SourceURL = newerSrv.URL
	if v, avail, err := store.CheckUpdate("gh-up"); err != nil || !avail || v != "1.1.0" {
		t.Fatalf("应检测到新版本：v=%q avail=%v err=%v", v, avail, err)
	}

	// same version
	sameSrv := newFixedServer(t, `{"name":"gh-up","version":"1.0.0"}`, http.StatusOK)
	p.SourceURL = sameSrv.URL
	if v, avail, err := store.CheckUpdate("gh-up"); err != nil || avail || v != "1.0.0" {
		t.Fatalf("版本相同不应更新：v=%q avail=%v err=%v", v, avail, err)
	}

	// manifest parse failure
	badSrv := newFixedServer(t, `{bad`, http.StatusOK)
	p.SourceURL = badSrv.URL
	if _, _, err := store.CheckUpdate("gh-up"); err == nil {
		t.Fatal("非法清单应报错")
	}

	// non-200: silently return no update
	notFoundSrv := newFixedServer(t, `{}`, http.StatusNotFound)
	p.SourceURL = notFoundSrv.URL
	if v, avail, err := store.CheckUpdate("gh-up"); err != nil || avail || v != "" {
		t.Fatalf("非 200 应返回无更新：v=%q avail=%v err=%v", v, avail, err)
	}

	// network error
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	p.SourceURL = closedURL
	if _, _, err := store.CheckUpdate("gh-up"); err == nil {
		t.Fatal("网络错误应报错")
	}
}

// --- Registry: audit log and listing ---

func TestRegistryAuditAndLists(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	noop := func(ctx *PluginContext) *BlockingResult { return nil }
	reg.Register(&Plugin{Name: "audit-p", Enabled: true, OnRequest: noop})

	logs := reg.GetAuditLog()
	if len(logs) != 1 || logs[0].Action != "register" || logs[0].Plugin != "audit-p" {
		t.Fatalf("注册审计日志不正确：%+v", logs)
	}
	if logs[0].Timestamp == "" {
		t.Fatal("审计日志应有时间戳")
	}

	if plugins := reg.ListPlugins(); len(plugins) != 1 || plugins[0].Name != "audit-p" {
		t.Fatalf("ListPlugins 结果不正确：%+v", plugins)
	}

	events := reg.GetActiveEvents()
	if len(events) != 1 || events[0] != HookOnRequest {
		t.Fatalf("GetActiveEvents 应包含 onRequest，实际 %v", events)
	}

	reg.Disable("audit-p")
	reg.Enable("audit-p")
	if logs := reg.GetAuditLog(); len(logs) != 3 {
		t.Fatalf("应有 3 条审计记录，实际 %d", len(logs))
	}
}

func TestRegistryAuditCap(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	for i := 0; i < maxAuditEntries+20; i++ {
		reg.Register(&Plugin{Name: fmt.Sprintf("p-%d", i)})
	}
	if got := len(reg.GetAuditLog()); got != maxAuditEntries {
		t.Fatalf("审计日志应被截断为 %d 条，实际 %d", maxAuditEntries, got)
	}
}

// --- Registry: boundary branches ---

func TestRegistryEdgeCases(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	// empty-name registration is ignored
	reg.Register(&Plugin{Name: ""})
	if len(reg.ListPlugins()) != 0 {
		t.Fatal("空名称插件不应被注册")
	}
	if len(reg.GetAuditLog()) != 0 {
		t.Fatal("空名称插件不应产生审计日志")
	}

	// enable/disable/query of an unknown plugin
	if reg.Enable("nope") {
		t.Fatal("启用未知插件应返回 false")
	}
	if reg.Disable("nope") {
		t.Fatal("禁用未知插件应返回 false")
	}
	if reg.IsEnabled("nope") {
		t.Fatal("未知插件应为未启用")
	}

	// repeated enable does not register hooks again
	noop := func(ctx *PluginContext) *BlockingResult { return nil }
	reg.Register(&Plugin{Name: "dup", Enabled: true, OnRequest: noop})
	reg.Enable("dup")
	if got := len(reg.GetHooks(HookOnRequest)); got != 1 {
		t.Fatalf("重复启用后应有 1 个 hook，实际 %d", got)
	}
}

func TestRegistryFilteringKeepsOthers(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	noop := func(ctx *PluginContext) *BlockingResult { return nil }
	reg.Register(&Plugin{Name: "a", Priority: 1, Enabled: true, OnRequest: noop})
	reg.Register(&Plugin{Name: "b", Priority: 2, Enabled: true, OnRequest: noop})
	if got := len(reg.GetHooks(HookOnRequest)); got != 2 {
		t.Fatalf("应有 2 个 hook，实际 %d", got)
	}

	reg.Disable("a")
	hooks := reg.GetHooks(HookOnRequest)
	if len(hooks) != 1 || hooks[0].PluginName != "b" {
		t.Fatalf("禁用 a 后应只剩 b，实际 %+v", hooks)
	}

	reg.Enable("a")
	if got := len(reg.GetHooks(HookOnRequest)); got != 2 {
		t.Fatalf("重新启用 a 后应有 2 个 hook，实际 %d", got)
	}

	reg.Unregister("b")
	hooks = reg.GetHooks(HookOnRequest)
	if len(hooks) != 1 || hooks[0].PluginName != "a" {
		t.Fatalf("注销 b 后应只剩 a，实际 %+v", hooks)
	}
}

// --- hooks: panic isolation and rate limiting ---

func TestSafeHookPanicIsolation(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	reg.Register(&Plugin{
		Name:    "panic-plugin",
		Enabled: true,
		OnRequest: func(ctx *PluginContext) *BlockingResult {
			panic("boom")
		},
	})

	result := reg.RunOnRequest(&PluginContext{RequestID: "r"})
	if result == nil {
		t.Fatal("panic 不应导致 EmitHookBlocking 返回 nil")
	}
	if result.Blocked {
		t.Fatal("panic 的 handler 不应阻塞请求")
	}
}

func TestEmitHookRateLimit(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	count := 0
	reg.Register(&Plugin{
		Name:    "err-rate",
		Enabled: true,
		OnError: func(ctx *PluginContext) *BlockingResult {
			count++
			return nil
		},
	})

	for i := 0; i < 150; i++ {
		reg.RunOnError(&PluginContext{})
	}
	if count != 100 {
		t.Fatalf("错误钩子应在 100 次后被限流，实际执行 %d 次", count)
	}
}

func TestRunOnResponseNilAndRateLimit(t *testing.T) {
	reg := NewRegistry()
	defer reg.Reset()

	count := 0
	reg.Register(&Plugin{
		Name:    "resp-rate",
		Enabled: true,
		OnResponse: func(ctx *PluginContext) *BlockingResult {
			count++
			return nil
		},
	})

	orig := map[string]interface{}{"x": 1}
	if got := reg.RunOnResponse(&PluginContext{}, orig); got == nil {
		t.Fatal("handler 返回 nil 时应保留原响应")
	}

	for i := 0; i < 150; i++ {
		reg.RunOnResponse(&PluginContext{}, orig)
	}
	// The first round is not counted; of the following 150 calls only the first 100 are not rate-limited (the in-window count includes the first round's 1 call)
	if count != 100 {
		t.Fatalf("响应钩子应被限流到 100 次，实际执行 %d 次", count)
	}
}
