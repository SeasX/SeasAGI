package tunnel

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// withPlatform temporarily overrides the platform used to select the pinned
// asset, so tests are deterministic regardless of the host platform.
func withPlatform(t *testing.T, goos, goarch string) {
	t.Helper()
	old := cloudflaredPlatform
	cloudflaredPlatform = func() (string, string) { return goos, goarch }
	t.Cleanup(func() { cloudflaredPlatform = old })
}

// withDownloadURL temporarily replaces the release URL builder, allowing tests
// to point the downloader at an httptest server instead of GitHub.
func withDownloadURL(t *testing.T, fn func(string) string) {
	t.Helper()
	old := cloudflaredDownloadURL
	cloudflaredDownloadURL = fn
	t.Cleanup(func() { cloudflaredDownloadURL = old })
}

// withAsset temporarily overrides a pinned asset entry.
func withAsset(t *testing.T, key string, asset cloudflaredAsset) {
	t.Helper()
	old, ok := cloudflaredAssets[key]
	cloudflaredAssets[key] = asset
	t.Cleanup(func() {
		if ok {
			cloudflaredAssets[key] = old
		} else {
			delete(cloudflaredAssets, key)
		}
	})
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// installCachedCloudflared places a fake binary plus its sidecar digest in the
// self-managed cache for the current (forced) platform.
func installCachedCloudflared(t *testing.T, goos, home string, content []byte, executable bool) string {
	t.Helper()
	dir := filepath.Join(home, ".seasagi", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "cloudflared-" + cloudflaredVersion
	if goos == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	mode := os.FileMode(0o600)
	if executable {
		mode = 0o700
	}
	if err := os.WriteFile(p, content, mode); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	if err := os.WriteFile(p+".sha256", []byte(hex.EncodeToString(sum[:])), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func buildTGZ(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// Directories first, then regular files, in sorted order for determinism.
	for _, name := range names {
		if files[name] != nil {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		data := files[name]
		if data == nil {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// waitUntil polls cond for at most d, returning false on timeout.
func waitUntil(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// ---------------------------------------------------------------------------
// CloudflareTunnel: lifecycle and output parsing
// ---------------------------------------------------------------------------

func TestCloudflareTunnelInitialState(t *testing.T) {
	tun := NewCloudflareTunnel(8080)
	if tun.IsRunning() {
		t.Fatal("new tunnel must not be running")
	}
	if got := tun.GetURL(); got != "" {
		t.Fatalf("new tunnel URL = %q, want empty", got)
	}
	// Stop before start must be a no-op.
	if err := tun.Stop(); err != nil {
		t.Fatalf("Stop before start: %v", err)
	}
}

func TestCloudflareTunnelStartStopRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake binaries are Unix shell scripts and cannot execute on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "darwin", "arm64")

	script := "#!/bin/sh\necho 'INF https://fake-tunnel.trycloudflare.com ready' 1>&2\nwhile :; do sleep 0.1; done\n"
	installCachedCloudflared(t, "darwin", home, []byte(script), true)

	tun := NewCloudflareTunnel(8080)
	if err := tun.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = tun.Stop() })

	if !tun.IsRunning() {
		t.Fatal("tunnel should be running")
	}
	// Second Start is a no-op.
	if err := tun.Start(context.Background()); err != nil {
		t.Fatalf("second Start: %v", err)
	}

	url, err := tun.WaitForURL(3 * time.Second)
	if err != nil {
		t.Fatalf("WaitForURL: %v", err)
	}
	if url != "https://fake-tunnel.trycloudflare.com" {
		t.Fatalf("WaitForURL = %q", url)
	}
	if got := tun.GetURL(); got != url {
		t.Fatalf("GetURL = %q, want %q", got, url)
	}

	if err := tun.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if tun.IsRunning() {
		t.Fatal("tunnel should be stopped")
	}
	if got := tun.GetURL(); got != "" {
		t.Fatalf("URL after Stop = %q, want empty", got)
	}
}

func TestCloudflareTunnelStartNotExecutable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "darwin", "arm64")
	installCachedCloudflared(t, "darwin", home, []byte("not executable"), false)

	tun := NewCloudflareTunnel(8080)
	if err := tun.Start(context.Background()); err == nil {
		_ = tun.Stop()
		t.Fatal("expected error when binary is not executable")
	}
	if tun.IsRunning() {
		t.Fatal("tunnel must not report running after failed start")
	}
}

func TestCloudflareTunnelStartEnsureError(t *testing.T) {
	// HOME points at a regular file so the cache dir cannot be created.
	base := t.TempDir()
	homeFile := filepath.Join(base, "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	tun := NewCloudflareTunnel(8080)
	if err := tun.Start(context.Background()); err == nil {
		_ = tun.Stop()
		t.Fatal("expected error when cloudflared unavailable")
	}
}

func TestCloudflareWatchOutputParsing(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"space-delimited", "2025 INF https://a.trycloudflare.com ready\n", "https://a.trycloudflare.com"},
		{"quoted", `url="https://b.trycloudflare.com"` + "\n", "https://b.trycloudflare.com"},
		{"no-delimiter", "https://c.trycloudflare.com\n", "https://c.trycloudflare.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tun := NewCloudflareTunnel(8080)
			tun.watchOutput(strings.NewReader(tc.input))
			if got := tun.GetURL(); got != tc.want {
				t.Fatalf("URL = %q, want %q", got, tc.want)
			}
		})
	}

	// Lines that do not match must leave the URL empty.
	tun := NewCloudflareTunnel(8080)
	tun.watchOutput(strings.NewReader("nothing interesting\nhttps://example.com\n"))
	if got := tun.GetURL(); got != "" {
		t.Fatalf("URL = %q, want empty", got)
	}
}

func TestCloudflareWaitForURLTimeout(t *testing.T) {
	tun := NewCloudflareTunnel(8080)
	start := time.Now()
	if _, err := tun.WaitForURL(600 * time.Millisecond); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("WaitForURL took too long: %s", elapsed)
	}
}

func TestCloudflaredAssetFor(t *testing.T) {
	if _, ok := cloudflaredAssetFor("darwin", "arm64"); !ok {
		t.Fatal("darwin/arm64 should be supported")
	}
	if _, ok := cloudflaredAssetFor("plan9", "mips"); ok {
		t.Fatal("plan9/mips should be unsupported")
	}
}

// ---------------------------------------------------------------------------
// ensureCloudflared / cache verification
// ---------------------------------------------------------------------------

func TestEnsureCloudflaredUnsupportedPlatform(t *testing.T) {
	withPlatform(t, "plan9", "mips")
	if _, err := ensureCloudflared(); err == nil {
		t.Fatal("expected error for unsupported platform")
	}
}

func TestEnsureCloudflaredCacheHit(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "darwin", "arm64")
	p := installCachedCloudflared(t, "darwin", home, []byte("cached-binary"), true)

	got, err := ensureCloudflared()
	if err != nil {
		t.Fatalf("ensureCloudflared: %v", err)
	}
	if got != p {
		t.Fatalf("path = %q, want %q", got, p)
	}
}

func TestEnsureCloudflaredCorruptCacheRedownloads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "darwin", "arm64")

	// Cache a binary but no sidecar digest, forcing verification failure.
	dir := filepath.Join(home, ".seasagi", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "cloudflared-"+cloudflaredVersion)
	if err := os.WriteFile(binPath, []byte("corrupt"), 0o700); err != nil {
		t.Fatal(err)
	}

	binary := []byte("#!/bin/sh\n")
	tgz := buildTGZ(t, map[string][]byte{"cloudflared": binary})
	withAsset(t, "darwin/arm64", cloudflaredAsset{Name: "test.tgz", SHA256: sha256Hex(tgz), Archive: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(tgz)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	got, err := ensureCloudflared()
	if err != nil {
		t.Fatalf("ensureCloudflared: %v", err)
	}
	if got != binPath {
		t.Fatalf("path = %q, want %q", got, binPath)
	}
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, binary) {
		t.Fatalf("installed binary = %q, want %q", data, binary)
	}
}

func TestEnsureCloudflaredWindowsSuffix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "windows", "amd64")

	payload := []byte("windows-binary")
	withAsset(t, "windows/amd64", cloudflaredAsset{Name: "bin.exe", SHA256: sha256Hex(payload)})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	got, err := ensureCloudflared()
	if err != nil {
		t.Fatalf("ensureCloudflared: %v", err)
	}
	want := filepath.Join(home, ".seasagi", "bin", "cloudflared-"+cloudflaredVersion+".exe")
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func TestCloudflaredDownloadURLDefault(t *testing.T) {
	got := cloudflaredDownloadURL("asset.bin")
	want := "https://github.com/cloudflare/cloudflared/releases/download/" + cloudflaredVersion + "/asset.bin"
	if got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
}

func TestEnsureCloudflaredDownloadFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	withPlatform(t, "darwin", "arm64")

	withAsset(t, "darwin/arm64", cloudflaredAsset{Name: "test.tgz", SHA256: strings.Repeat("a", 64), Archive: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	if _, err := ensureCloudflared(); err == nil {
		t.Fatal("expected download failure error")
	}
}

func TestCloudflaredCacheDirMkdirError(t *testing.T) {
	base := t.TempDir()
	homeFile := filepath.Join(base, "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	if _, err := cloudflaredCacheDir(); err == nil {
		t.Fatal("expected mkdir error")
	}
}

func TestVerifyCachedCloudflared(t *testing.T) {
	dir := t.TempDir()
	content := []byte("payload")
	p := filepath.Join(dir, "bin")
	if err := os.WriteFile(p, content, 0o700); err != nil {
		t.Fatal(err)
	}
	digest := sha256Hex(content)

	// Non-archive asset verifies directly against the pinned digest.
	if err := verifyCachedCloudflared(p, cloudflaredAsset{SHA256: digest}); err != nil {
		t.Fatalf("valid digest: %v", err)
	}
	if err := verifyCachedCloudflared(p, cloudflaredAsset{SHA256: strings.Repeat("0", 64)}); err == nil {
		t.Fatal("mismatched digest must fail")
	}

	// Archive asset requires a sidecar marker.
	if err := verifyCachedCloudflared(p, cloudflaredAsset{Archive: true}); err == nil {
		t.Fatal("missing sidecar must fail")
	}
	if err := os.WriteFile(p+".sha256", []byte("not-a-digest"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyCachedCloudflared(p, cloudflaredAsset{Archive: true}); err == nil {
		t.Fatal("invalid sidecar digest must fail")
	}
	if err := os.WriteFile(p+".sha256", []byte(digest+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyCachedCloudflared(p, cloudflaredAsset{Archive: true}); err != nil {
		t.Fatalf("valid sidecar: %v", err)
	}
}

func TestVerifyFileSHA256OpenError(t *testing.T) {
	if err := verifyFileSHA256(filepath.Join(t.TempDir(), "missing"), strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestIsHexDigest(t *testing.T) {
	if !isHexDigest(strings.Repeat("a", 64)) {
		t.Fatal("valid 64-char hex rejected")
	}
	if isHexDigest("abc") {
		t.Fatal("short digest accepted")
	}
	if isHexDigest(strings.Repeat("z", 64)) {
		t.Fatal("non-hex 64-char digest accepted")
	}
}

// ---------------------------------------------------------------------------
// downloadCloudflared
// ---------------------------------------------------------------------------

func TestDownloadCloudflaredSuccess(t *testing.T) {
	payload := []byte("cloudflared-binary")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	dir := t.TempDir()
	binPath := filepath.Join(dir, "cloudflared")
	if err := downloadCloudflared(binPath, cloudflaredAsset{Name: "bin", SHA256: sha256Hex(payload)}); err != nil {
		t.Fatalf("downloadCloudflared: %v", err)
	}
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("installed = %q, want %q", data, payload)
	}
	marker, err := os.ReadFile(binPath + ".sha256")
	if err != nil {
		t.Fatalf("digest marker: %v", err)
	}
	if strings.TrimSpace(string(marker)) != sha256Hex(payload) {
		t.Fatalf("marker = %q", marker)
	}
}

func TestDownloadCloudflaredArchiveSuccess(t *testing.T) {
	binary := []byte("#!/bin/sh\n")
	tgz := buildTGZ(t, map[string][]byte{"dir/": nil, "cloudflared": binary})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(tgz)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	binPath := filepath.Join(t.TempDir(), "cloudflared")
	if err := downloadCloudflared(binPath, cloudflaredAsset{Name: "a.tgz", SHA256: sha256Hex(tgz), Archive: true}); err != nil {
		t.Fatalf("downloadCloudflared: %v", err)
	}
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, binary) {
		t.Fatalf("extracted = %q, want %q", data, binary)
	}
}

func TestDownloadCloudflaredConnectionError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	withDownloadURL(t, func(string) string { return "http://" + addr })

	err = downloadCloudflared(filepath.Join(t.TempDir(), "bin"), cloudflaredAsset{Name: "bin", SHA256: strings.Repeat("0", 64)})
	if err == nil {
		t.Fatal("expected connection error")
	}
}

func TestDownloadCloudflaredHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	err := downloadCloudflared(filepath.Join(t.TempDir(), "bin"), cloudflaredAsset{Name: "bin", SHA256: strings.Repeat("0", 64)})
	if err == nil {
		t.Fatal("expected HTTP error")
	}
}

func TestDownloadCloudflaredDigestMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	err := downloadCloudflared(filepath.Join(t.TempDir(), "bin"), cloudflaredAsset{Name: "bin", SHA256: strings.Repeat("0", 64)})
	if err == nil {
		t.Fatal("expected digest mismatch error")
	}
}

func TestDownloadCloudflaredCreateTempError(t *testing.T) {
	payload := []byte("payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	// Parent directory does not exist, so CreateTemp fails.
	binPath := filepath.Join(t.TempDir(), "missing", "bin")
	err := downloadCloudflared(binPath, cloudflaredAsset{Name: "bin", SHA256: sha256Hex(payload)})
	if err == nil {
		t.Fatal("expected create temp error")
	}
}

func TestDownloadCloudflaredRenameError(t *testing.T) {
	payload := []byte("payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	// binPath is an existing directory, so rename onto it fails.
	binPath := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(binPath, 0o700); err != nil {
		t.Fatal(err)
	}
	err := downloadCloudflared(binPath, cloudflaredAsset{Name: "bin", SHA256: sha256Hex(payload)})
	if err == nil {
		t.Fatal("expected rename error")
	}
}

func TestDownloadCloudflaredMarkerWriteError(t *testing.T) {
	payload := []byte("payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	dir := t.TempDir()
	binPath := filepath.Join(dir, "bin")
	// A directory at the marker path makes WriteFile fail.
	if err := os.Mkdir(binPath+".sha256", 0o700); err != nil {
		t.Fatal(err)
	}
	err := downloadCloudflared(binPath, cloudflaredAsset{Name: "bin", SHA256: sha256Hex(payload)})
	if err == nil {
		t.Fatal("expected marker write error")
	}
	if _, statErr := os.Stat(binPath); !os.IsNotExist(statErr) {
		t.Fatal("binPath should be removed after marker write failure")
	}
}

func TestDownloadCloudflaredExtractError(t *testing.T) {
	badTGZ := []byte("not a gzip archive")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(badTGZ)
	}))
	defer srv.Close()
	withDownloadURL(t, func(string) string { return srv.URL })

	err := downloadCloudflared(filepath.Join(t.TempDir(), "bin"), cloudflaredAsset{Name: "a.tgz", SHA256: sha256Hex(badTGZ), Archive: true})
	if err == nil {
		t.Fatal("expected archive extraction error")
	}
}

// ---------------------------------------------------------------------------
// extractCloudflared
// ---------------------------------------------------------------------------

func TestExtractCloudflaredErrors(t *testing.T) {
	if _, err := extractCloudflared([]byte("garbage")); err == nil {
		t.Fatal("expected gzip error")
	}

	// Valid gzip, invalid tar stream.
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte("not tar data")); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := extractCloudflared(buf.Bytes()); err == nil {
		t.Fatal("expected tar read error")
	}

	// Archive without a cloudflared binary.
	noBin := buildTGZ(t, map[string][]byte{"other": []byte("x")})
	if _, err := extractCloudflared(noBin); err == nil {
		t.Fatal("expected missing binary error")
	}
}

// ---------------------------------------------------------------------------
// Manager
// ---------------------------------------------------------------------------

func TestManagerCloudflareLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake binaries are Unix shell scripts and cannot execute on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	// The manager constructs its own tunnel, which resolves the pinned asset.
	withPlatform(t, "darwin", "arm64")

	script := "#!/bin/sh\necho 'https://manager-test.trycloudflare.com' 1>&2\nwhile :; do sleep 0.1; done\n"
	installCachedCloudflared(t, "darwin", home, []byte(script), true)

	m := NewManager(9090)
	if m.IsRunning() {
		t.Fatal("manager should not be running initially")
	}
	if err := m.Start(context.Background(), TypeCloudflare); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop() })

	if !m.IsRunning() {
		t.Fatal("manager should be running")
	}
	// Already-running Start is a no-op.
	if err := m.Start(context.Background(), TypeCloudflare); err != nil {
		t.Fatalf("second Start: %v", err)
	}

	status := m.GetStatus()
	if status["running"] != true {
		t.Fatalf("status running = %v", status["running"])
	}
	if status["active_type"] != string(TypeCloudflare) {
		t.Fatalf("status active_type = %v", status["active_type"])
	}
	if status["local_port"] != 9090 {
		t.Fatalf("status local_port = %v", status["local_port"])
	}

	if !waitUntil(3*time.Second, func() bool { return m.GetURL() != "" }) {
		t.Fatal("manager URL never became available")
	}
	if got := m.GetURL(); got != "https://manager-test.trycloudflare.com" {
		t.Fatalf("GetURL = %q", got)
	}

	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.IsRunning() {
		t.Fatal("manager should be stopped")
	}
	if got := m.GetURL(); got != "" {
		t.Fatalf("GetURL after Stop = %q, want empty", got)
	}
	// Stop when already stopped is a no-op.
	if err := m.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestManagerTailscaleLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake binaries are Unix shell scripts and cannot execute on Windows")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = \"status\" ]; then printf '%s' '{\"Self\":{\"DNSName\":\"node.ts.net.\"},\"TailscaleIPs\":[\"100.64.0.1\"]}'; fi\nexit 0\n"
	writeScript(t, dir, "tailscale", script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	m := NewManager(7070)
	if err := m.Start(context.Background(), TypeTailscale); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop() })

	if !m.IsRunning() {
		t.Fatal("manager should be running")
	}
	if got := m.GetURL(); got != "https://node.ts.net" {
		t.Fatalf("GetURL = %q", got)
	}
	if status := m.GetStatus(); status["active_type"] != string(TypeTailscale) {
		t.Fatalf("active_type = %v", status["active_type"])
	}

	if err := m.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.IsRunning() {
		t.Fatal("manager should stop")
	}
}

func TestManagerStartUnknownType(t *testing.T) {
	m := NewManager(8080)
	if err := m.Start(context.Background(), TunnelType("bogus")); err == nil {
		t.Fatal("expected error for unknown tunnel type")
	}
	if m.IsRunning() {
		t.Fatal("manager must not be running")
	}
}

func TestManagerStartCloudflareError(t *testing.T) {
	base := t.TempDir()
	homeFile := filepath.Join(base, "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	m := NewManager(8080)
	if err := m.Start(context.Background(), TypeCloudflare); err == nil {
		t.Fatal("expected cloudflare start error")
	}
	if m.IsRunning() {
		t.Fatal("manager must not be running after failed start")
	}
}

func TestManagerStartTailscaleError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := NewManager(8080)
	if err := m.Start(context.Background(), TypeTailscale); err == nil {
		t.Fatal("expected tailscale start error")
	}
}

func TestManagerGetURLNoActive(t *testing.T) {
	m := NewManager(8080)
	if got := m.GetURL(); got != "" {
		t.Fatalf("GetURL = %q, want empty", got)
	}
}

func TestManagerCheckReachability(t *testing.T) {
	cases := []struct {
		name   string
		status int
		want   bool
	}{
		{"ok", http.StatusOK, true},
		{"unauthorized", http.StatusUnauthorized, true},
		{"server-error", http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			m := NewManager(8080)
			m.active = TypeCloudflare
			m.cf.url = srv.URL

			if got := m.CheckReachability(); got != tc.want {
				t.Fatalf("CheckReachability = %v, want %v", got, tc.want)
			}
		})
	}

	// Empty URL short-circuits to false.
	m := NewManager(8080)
	if m.CheckReachability() {
		t.Fatal("empty URL must be unreachable")
	}

	// Connection failure returns false.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := srv.URL
	srv.Close()
	m2 := NewManager(8080)
	m2.active = TypeCloudflare
	m2.cf.url = closedURL
	if m2.CheckReachability() {
		t.Fatal("closed server must be unreachable")
	}
}

// ---------------------------------------------------------------------------
// TailscaleTunnel
// ---------------------------------------------------------------------------

func TestTailscaleTunnelLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake binaries are Unix shell scripts and cannot execute on Windows")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = \"status\" ]; then printf '%s' '{\"Self\":{\"DNSName\":\"node.ts.net.\"}}'; fi\nexit 0\n"
	writeScript(t, dir, "tailscale", script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tun := NewTailscaleTunnel(8080)
	if tun.IsRunning() {
		t.Fatal("new tunnel must not be running")
	}
	if err := tun.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = tun.Stop() })

	if !tun.IsRunning() {
		t.Fatal("tunnel should be running")
	}
	if err := tun.Start(context.Background()); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if got := tun.GetURL(); got != "https://node.ts.net" {
		t.Fatalf("GetURL = %q", got)
	}

	if err := tun.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if tun.IsRunning() {
		t.Fatal("tunnel should be stopped")
	}
	// Stop when already stopped is a no-op.
	if err := tun.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
}

func TestTailscaleTunnelNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tun := NewTailscaleTunnel(8080)
	if err := tun.Start(context.Background()); err == nil {
		t.Fatal("expected error when tailscale CLI is missing")
	}
	if tun.IsRunning() {
		t.Fatal("tunnel must not be running")
	}
}

func TestTailscaleTunnelStartFailure(t *testing.T) {
	dir := t.TempDir()
	// An executable that is not a valid binary: LookPath succeeds but Start fails.
	writeScript(t, dir, "tailscale", "this is not an executable format")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	tun := NewTailscaleTunnel(8080)
	if err := tun.Start(context.Background()); err == nil {
		_ = tun.Stop()
		t.Fatal("expected start failure for invalid binary")
	}
	if tun.IsRunning() {
		t.Fatal("tunnel must not be running")
	}
}

func TestTailscaleTunnelGetURLErrors(t *testing.T) {
	cases := []struct {
		name   string
		script string
	}{
		{"command-error", "#!/bin/sh\nexit 1\n"},
		{"invalid-json", "#!/bin/sh\nprintf 'not-json'\n"},
		{"empty-dns", "#!/bin/sh\nprintf '{\"Self\":{\"DNSName\":\"\"}}'\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeScript(t, dir, "tailscale", tc.script)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			tun := NewTailscaleTunnel(8080)
			if got := tun.GetURL(); got != "" {
				t.Fatalf("GetURL = %q, want empty", got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// NgrokTunnelManager: remaining branch
// ---------------------------------------------------------------------------

func TestNgrokStopWhenNotRunning(t *testing.T) {
	mgr := NewNgrokTunnelManager()
	if err := mgr.Stop(); err != nil {
		t.Fatalf("Stop when not running: %v", err)
	}
	if got := mgr.GetStatus(); got.Phase != PhaseStopped {
		t.Fatalf("phase = %s, want stopped", got.Phase)
	}
}
