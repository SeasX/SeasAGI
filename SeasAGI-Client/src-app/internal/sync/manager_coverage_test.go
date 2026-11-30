package sync

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerConfigAccessors(t *testing.T) {
	mgr := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: "/tmp/x"})
	if mgr.GetConfig().Provider != ProviderLocal {
		t.Fatal("GetConfig 未返回初始配置")
	}

	mgr.UpdateConfig(SyncConfig{Provider: ProviderDropbox})
	if mgr.GetConfig().Provider != ProviderDropbox {
		t.Fatal("UpdateConfig 未生效")
	}

	if st := mgr.GetStatus(); st.Status != "" {
		t.Fatalf("初始状态应为空，实际 %q", st.Status)
	}
}

func TestManagerUnsupportedProvider(t *testing.T) {
	mgr := NewManager(SyncConfig{Provider: "ftp"})
	if err := mgr.Push(t.TempDir()); err == nil {
		t.Fatal("未知 provider 的 Push 应报错")
	}
	if st := mgr.GetStatus(); st.Status != "error" || st.Error == "" {
		t.Fatalf("失败后状态应记录错误，实际 %+v", st)
	}
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("未知 provider 的 Pull 应报错")
	}
}

func TestManagerDropboxUnsupported(t *testing.T) {
	mgr := NewManager(SyncConfig{Provider: ProviderDropbox})
	if err := mgr.Push(t.TempDir()); err == nil {
		t.Fatal("Dropbox Push 应返回未实现错误")
	}
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("Dropbox Pull 应返回未实现错误")
	}
}

func TestManagerLocalMissingRemotePath(t *testing.T) {
	mgr := NewManager(SyncConfig{Provider: ProviderLocal})
	if err := mgr.Push(t.TempDir()); err == nil {
		t.Fatal("缺少 RemotePath 的 Push 应报错")
	}
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("缺少 RemotePath 的 Pull 应报错")
	}
}

func TestManagerLocalPushPullSuccess(t *testing.T) {
	t.Setenv(syncHMACEnv, "local-key")

	localDir := t.TempDir()
	remoteDir := t.TempDir()
	payload := []byte(`[{"name":"local"}]`)
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: remoteDir})
	if err := mgr.Push(localDir); err != nil {
		t.Fatalf("local Push: %v", err)
	}
	if st := mgr.GetStatus(); st.Status != "success" {
		t.Fatalf("Push 后状态应为 success，实际 %+v", st)
	}

	target := t.TempDir()
	puller := NewManager(SyncConfig{Provider: ProviderLocal, RemotePath: remoteDir})
	if err := puller.Pull(target); err != nil {
		t.Fatalf("local Pull: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "mcp_servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("本地同步内容不一致: %s", got)
	}
}

func TestManagerICloudPushPull(t *testing.T) {
	t.Setenv(syncHMACEnv, "icloud-key")
	t.Setenv("HOME", t.TempDir())

	localDir := t.TempDir()
	payload := []byte(`[{"name":"icloud"}]`)
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderICloud})
	if err := mgr.Push(localDir); err != nil {
		t.Fatalf("iCloud Push: %v", err)
	}

	target := t.TempDir()
	puller := NewManager(SyncConfig{Provider: ProviderICloud})
	if err := puller.Pull(target); err != nil {
		t.Fatalf("iCloud Pull: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "mcp_servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("iCloud 同步内容不一致: %s", got)
	}
}

func TestManagerICloudPullMissingDir(t *testing.T) {
	t.Setenv(syncHMACEnv, "k")
	t.Setenv("HOME", t.TempDir())

	mgr := NewManager(SyncConfig{Provider: ProviderICloud})
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("缺少 iCloud 目录时应报错")
	}
}

// newWebDAVStoreServer 启动一个内存 WebDAV 假服务，支持 PUT/GET。
func newWebDAVStoreServer(t *testing.T) (*httptest.Server, map[string][]byte) {
	t.Helper()
	store := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			store[name] = b
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			data, ok := store[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(server.Close)
	return server, store
}

func TestManagerWebDAVPushPull(t *testing.T) {
	t.Setenv(syncHMACEnv, "webdav-key")

	server, store := newWebDAVStoreServer(t)

	localDir := t.TempDir()
	payload := []byte(`[{"name":"webdav"}]`)
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL, Username: "u", Password: "p"})
	if err := mgr.Push(localDir); err != nil {
		t.Fatalf("WebDAV Push: %v", err)
	}
	if _, ok := store["mcp_servers.json"]; !ok {
		t.Fatal("Push 后远端应存在该文件")
	}

	target := t.TempDir()
	puller := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	if err := puller.Pull(target); err != nil {
		t.Fatalf("WebDAV Pull: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "mcp_servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("WebDAV 同步内容不一致: %s", got)
	}
}

func TestManagerWebDAVValidation(t *testing.T) {
	cases := []string{
		"",                        // 空 URL
		"http://example.com",      // 非回环的明文 http
		"ftp://127.0.0.1",         // 不支持的 scheme
		"http://169.254.169.254",  // link-local 明文
		"https://169.254.169.254", // link-local（通过 scheme 校验但被链接本地校验拒绝）
	}
	for _, raw := range cases {
		mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: raw})
		if err := mgr.Push(t.TempDir()); err == nil {
			t.Fatalf("URL %q 的 Push 应报错", raw)
		}
		if err := mgr.Pull(t.TempDir()); err == nil {
			t.Fatalf("URL %q 的 Pull 应报错", raw)
		}
	}
}

func TestManagerWebDAVServerErrors(t *testing.T) {
	t.Setenv(syncHMACEnv, "webdav-key")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	if err := mgr.Push(localDir); err == nil {
		t.Fatal("PUT 500 应报错")
	}
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("GET 500 应报错")
	}
}

func TestManagerWebDAVPullNotFound(t *testing.T) {
	t.Setenv(syncHMACEnv, "k")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	target := t.TempDir()
	if err := mgr.Pull(target); err != nil {
		t.Fatalf("远端全部 404 应视为无内容: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "mcp_servers.json")); !os.IsNotExist(err) {
		t.Fatal("404 时不应写入本地文件")
	}
}

func TestManagerWebDAVPullRejectsTampered(t *testing.T) {
	t.Setenv(syncHMACEnv, "webdav-key")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("tampered-plaintext"))
	}))
	defer server.Close()

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	if err := mgr.Pull(t.TempDir()); err == nil {
		t.Fatal("验签失败应报错")
	}
}

func TestManagerWebDAVPullWriteError(t *testing.T) {
	t.Setenv(syncHMACEnv, "webdav-key")

	sealed, err := sealSyncFile([]byte(`[{"name":"x"}]`))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "mcp_servers.json") {
			w.Write(sealed)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	// 本地目标路径的父级是普通文件，writeSyncFile 会失败
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(blocker, "child")

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	if err := mgr.Pull(localDir); err == nil {
		t.Fatal("写入本地失败应返回错误")
	}
}

func TestManagerWebDAVPushSealError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	// 密钥库读取失败且随机源失败 → 签名密钥生成失败，Push 在签名阶段报错
	withFakeSyncKeychain(t, map[string]string{}, errors.New("missing"), nil)
	withFailingRand(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "mcp_servers.json"), []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(SyncConfig{Provider: ProviderWebDAV, WebDAVURL: server.URL})
	if err := mgr.Push(localDir); err == nil {
		t.Fatal("签名失败应报错")
	}
}

// --- sealSyncFile / openSyncFile 错误分支 ---

func TestSealSyncFileKeyError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, map[string]string{}, errors.New("missing"), nil)
	withFailingRand(t)

	if _, err := sealSyncFile([]byte("x")); err == nil {
		t.Fatal("无可用密钥时应报错")
	}
}

func TestOpenSyncFileKeyError(t *testing.T) {
	t.Setenv(syncHMACEnv, "")
	withFakeSyncKeychain(t, nil, errors.New("missing"), nil)

	if _, err := openSyncFile([]byte("x")); err == nil {
		t.Fatal("无验签密钥时应报错")
	}
}

// --- syncDirs 写入错误分支 ---

func TestSyncDirsWriteError(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "mcp_servers.json"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 目标目录的父路径是普通文件，writeSyncFile 的 MkdirAll 会失败
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(blocker, "child")

	err := syncDirs(src, dst, func(b []byte) ([]byte, error) { return b, nil })
	if err == nil {
		t.Fatal("写入目标失败时应返回错误")
	}
}

// --- writeSyncFile 错误分支 ---

func TestWriteSyncFileMkdirError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 父路径是普通文件，MkdirAll 失败
	if err := writeSyncFile(filepath.Join(blocker, "child", "a.json"), []byte("d")); err == nil {
		t.Fatal("父路径为文件时 MkdirAll 应失败")
	}
}

func TestWriteSyncFileCreateTempError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := writeSyncFile(filepath.Join(dir, "a.json"), []byte("d")); err == nil {
		t.Fatal("目录不可写时创建临时文件应失败")
	}
}

func TestWriteSyncFileRenameError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.json")
	// 目标是一个非空目录，重命名覆盖会失败
	if err := os.MkdirAll(filepath.Join(target, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeSyncFile(target, []byte("d")); err == nil {
		t.Fatal("重命名为已存在的非空目录应失败")
	}
}
