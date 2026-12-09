package logging

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// resetGlobalLogger clears the package-level logger state and restores it after the test.
// Tests must not run in parallel because the logger is global.
func resetGlobalLogger(t *testing.T) {
	t.Helper()
	globalMu.Lock()
	logger = nil
	baseDir = ""
	globalMu.Unlock()
	t.Cleanup(func() {
		globalMu.Lock()
		l := logger
		logger = nil
		baseDir = ""
		globalMu.Unlock()
		if l != nil {
			l.mu.Lock()
			if l.file != nil {
				_ = l.file.Close()
			}
			l.mu.Unlock()
		}
	})
}

// newTempLogger installs a global logger backed by a temporary directory.
func newTempLogger(t *testing.T) *fileLogger {
	t.Helper()
	// Create the directory before registering the logger cleanup:
	// cleanups run LIFO, and the logger's file must be closed before
	// the TempDir cleanup tries to remove it (Windows cannot delete
	// an open file).
	dir := t.TempDir()
	resetGlobalLogger(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init: %v", err)
	}
	l := Logger()
	if l == nil {
		t.Fatal("Logger() returned nil after Init")
	}
	return l
}

func TestInitAccessorsAndClose(t *testing.T) {
	resetGlobalLogger(t)
	dir := t.TempDir()

	if err := Init(dir); err != nil {
		t.Fatalf("Init: %v", err)
	}
	// A second Init is a no-op.
	if err := Init(dir); err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if LogPath() != dir {
		t.Errorf("LogPath = %q, want %q", LogPath(), dir)
	}
	wantDir := filepath.Join(dir, clientLoggerName)
	if LogDir() != wantDir {
		t.Errorf("LogDir = %q, want %q", LogDir(), wantDir)
	}
	if LogFilePath() != wantDir {
		t.Errorf("LogFilePath = %q, want %q", LogFilePath(), wantDir)
	}
	if info, err := os.Stat(wantDir); err != nil || !info.IsDir() {
		t.Fatalf("log dir not created: %v", err)
	}

	// Close without any opened file is a no-op.
	if err := Close(); err != nil {
		t.Fatalf("Close without file: %v", err)
	}
}

func TestInitDefaultHome(t *testing.T) {
	resetGlobalLogger(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	if err := Init(""); err != nil {
		t.Fatalf("Init(\"\"): %v", err)
	}
	want := filepath.Join(home, ".seasagi", "logs")
	if LogPath() != want {
		t.Errorf("LogPath = %q, want %q", LogPath(), want)
	}
}

func TestInitMkdirError(t *testing.T) {
	resetGlobalLogger(t)
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Init(file); err == nil {
		t.Fatal("Init on a file path should fail")
	}
	if Logger() != nil {
		t.Fatal("logger should stay nil after failed Init")
	}
}

func TestEnsureInitViaLogDir(t *testing.T) {
	resetGlobalLogger(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	// First call initializes; second call takes the already-initialized branch.
	first := LogDir()
	second := LogDir()
	if first != second {
		t.Fatalf("LogDir changed between calls: %q vs %q", first, second)
	}
	if Logger() == nil {
		t.Fatal("ensureInit should have initialized the logger")
	}
}

func TestEnsureInitFallbackToTemp(t *testing.T) {
	resetGlobalLogger(t)
	// HOME pointing at a regular file makes Init("") fail; TMPDIR points to a writable dir
	// so the fallback path succeeds.
	homeFile := filepath.Join(t.TempDir(), "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)

	if got := LogDir(); got != filepath.Join(tmp, "seasagi-logs", clientLoggerName) {
		t.Fatalf("LogDir = %q, want fallback under TMPDIR", got)
	}
	if Logger() == nil {
		t.Fatal("fallback Init should have installed a logger")
	}
}

func TestLogAtUnavailable(t *testing.T) {
	resetGlobalLogger(t)
	homeFile := filepath.Join(t.TempDir(), "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	tmpFile := filepath.Join(t.TempDir(), "tmp-file")
	if err := os.WriteFile(tmpFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("TMPDIR", tmpFile)
	t.Setenv("TMP", tmpFile)
	t.Setenv("TEMP", tmpFile)

	if err := Error("boom"); err == nil {
		t.Fatal("Error should fail when no log directory is writable")
	}
	if Logger() != nil {
		t.Fatal("logger should remain nil")
	}
}

func TestLoggerWriteAllLevels(t *testing.T) {
	l := newTempLogger(t)
	dir := LogPath()
	ctx := map[string]string{"zeta": "1", "alpha": "2"}

	methods := []struct {
		name string
		fn   func(string, ...map[string]string) error
	}{
		{"INFO", l.Info},
		{"ERROR", l.Error},
		{"WARNING", l.Warning},
		{"DEBUG", l.Debug},
		{"NOTICE", l.Notice},
		{"CRITICAL", l.Critical},
		{"ALERT", l.Alert},
		{"EMERGENCY", l.Emergency},
	}
	for _, m := range methods {
		if err := m.fn(m.name+" msg", ctx); err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
	}
	// A nil context element must be skipped.
	if err := l.write("INFO", "no-context", nil); err != nil {
		t.Fatalf("write nil context: %v", err)
	}
	// Writing again on the same day reuses the open file.
	if err := l.Info("same day"); err != nil {
		t.Fatalf("same day write: %v", err)
	}
	// Force a day change so the previous handle is closed and a new file is opened.
	l.mu.Lock()
	l.day = "1999-01-01"
	l.mu.Unlock()
	if err := l.Info("new day"); err != nil {
		t.Fatalf("day change write: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, clientLoggerName, time.Now().Format("2006-01-02")+".log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "INFO | INFO msg | alpha=2 | zeta=1") {
		t.Errorf("missing formatted line with sorted context, got:\n%s", content)
	}
	for _, level := range []string{"ERROR", "WARNING", "DEBUG", "NOTICE", "CRITICAL", "ALERT", "EMERGENCY"} {
		if !strings.Contains(content, level+" | "+level+" msg") {
			t.Errorf("missing %s line in:\n%s", level, content)
		}
	}
	if !strings.Contains(content, "INFO | no-context") {
		t.Error("missing no-context line")
	}
}

func TestPackageLevelWrappers(t *testing.T) {
	newTempLogger(t)

	wrappers := []struct {
		name string
		fn   func(string, ...map[string]string) error
	}{
		{"Info", Info},
		{"Error", Error},
		{"Warning", Warning},
		{"Debug", Debug},
		{"Notice", Notice},
		{"Critical", Critical},
		{"Alert", Alert},
		{"Emergency", Emergency},
	}
	for _, w := range wrappers {
		if err := w.fn(w.name, map[string]string{"k": "v"}); err != nil {
			t.Fatalf("%s: %v", w.name, err)
		}
	}
	formatted := []struct {
		name string
		fn   func(string, ...any) error
	}{
		{"Infof", Infof},
		{"Errorf", Errorf},
		{"Warningf", Warningf},
		{"Debugf", Debugf},
	}
	for _, f := range formatted {
		if err := f.fn("%s-%d", f.name, 1); err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
	}
}

func TestCloseWithOpenedFile(t *testing.T) {
	l := newTempLogger(t)
	if err := l.Info("x"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Writing after Close reopens the daily file.
	if err := Info("after close"); err != nil {
		t.Fatalf("write after close: %v", err)
	}
}

func TestCloseReturnsUnderlyingError(t *testing.T) {
	l := newTempLogger(t)
	if err := l.Info("x"); err != nil {
		t.Fatalf("write: %v", err)
	}
	l.mu.Lock()
	f := l.file
	l.mu.Unlock()
	// Close the handle behind the logger's back so the subsequent Close reports an error.
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Close(); err == nil {
		t.Fatal("Close should surface the already-closed file error")
	}
}

func TestRotateAndWriteErrors(t *testing.T) {
	l := &fileLogger{dir: filepath.Join(t.TempDir(), "missing", "nested")}
	if err := l.rotate("2020-01-01"); err == nil {
		t.Fatal("rotate into a missing directory should fail")
	}
	if err := l.Info("x"); err == nil {
		t.Fatal("write should propagate the rotate error")
	}
}

func TestPayloadLoggingEnabled(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"1", true},
		{" 1 ", true},
		{"0", false},
		{"", false},
		{"true", false},
	}
	for _, tc := range cases {
		t.Setenv("SEASAGI_LOG_PAYLOADS", tc.value)
		if got := PayloadLoggingEnabled(); got != tc.want {
			t.Errorf("PayloadLoggingEnabled with %q = %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestIsSensitiveKeyEdges(t *testing.T) {
	cases := map[string]bool{
		"":                     false,
		"   ":                  false,
		"my_secret_field":      true,
		"private-key":          true,
		"x-api-key":            true,
		"credential":           true,
		"authorization-header": true,
		"session_token":        true,
		"TOKENS":               false,
		"tokencount":           false,
		"plain":                false,
	}
	for key, want := range cases {
		if got := IsSensitiveKey(key); got != want {
			t.Errorf("IsSensitiveKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestRedactPayloadSliceAndScalars(t *testing.T) {
	input := []interface{}{
		map[string]interface{}{"token": "abc", "safe": "ok"},
		"plain",
		42,
	}
	out, ok := RedactPayload(input).([]interface{})
	if !ok {
		t.Fatal("expected slice result")
	}
	inner := out[0].(map[string]interface{})
	if inner["token"] != "[REDACTED]" {
		t.Error("token inside slice should be redacted")
	}
	if inner["safe"] != "ok" {
		t.Error("safe field inside slice should be kept")
	}
	if out[1] != "plain" || out[2] != 42 {
		t.Errorf("scalars in slice changed: %v", out)
	}
	if RedactPayload(42) != 42 {
		t.Error("scalar should be returned unchanged")
	}
}

func TestRedactBearerTokenFormats(t *testing.T) {
	if got := RedactBearerToken(""); got != "" {
		t.Errorf("empty string: got %q", got)
	}
	cases := []string{
		"sk-1234567890abcdefghij",
		"AIza0123456789abcdefghijklmn",
		"ghp_0123456789abcdefghijklmn",
		"xoxb-0123456789abcde",
	}
	for _, token := range cases {
		got := RedactBearerToken("prefix " + token + " suffix")
		if strings.Contains(got, token) {
			t.Errorf("token %q not redacted in %q", token, got)
		}
		if !strings.Contains(got, "[REDACTED]") {
			t.Errorf("missing redaction marker in %q", got)
		}
	}
}

func TestSerializePayloadForStorageErrors(t *testing.T) {
	if got := SerializePayloadForStorage(make(chan int)); got != "" {
		t.Errorf("channel should fail to marshal, got %q", got)
	}
	if got := SerializePayloadForStorage(func() {}); got != "" {
		t.Errorf("func should fail to marshal, got %q", got)
	}
}

func TestLogRotatorLogPathAndTotalSizeEdges(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.log")
	r := NewLogRotator(missing, DefaultRotationConfig())
	if r.LogPath() != missing {
		t.Errorf("LogPath = %q, want %q", r.LogPath(), missing)
	}
	if total, err := r.TotalSize(); err != nil || total != 0 {
		t.Errorf("TotalSize(missing) = %d, %v; want 0, nil", total, err)
	}

	file := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(file, []byte("abc"), 0644); err != nil {
		t.Fatal(err)
	}
	r = NewLogRotator(file, DefaultRotationConfig())
	if total, err := r.TotalSize(); err != nil || total != 3 {
		t.Errorf("TotalSize(file) = %d, %v; want 3, nil", total, err)
	}

	// A path nested under a regular file yields ENOTDIR, which is not "not exist".
	notDir := filepath.Join(file, "child.log")
	r = NewLogRotator(notDir, DefaultRotationConfig())
	if runtime.GOOS != "windows" {
		if _, err := r.TotalSize(); err == nil {
			t.Error("TotalSize should fail with ENOTDIR")
		}
	}
}

func TestCheckAndRotateNoFileAndBelowThreshold(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.log")
	if err := NewLogRotator(missing, DefaultRotationConfig()).CheckAndRotate(); err != nil {
		t.Errorf("CheckAndRotate(missing) = %v, want nil", err)
	}

	file := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(file, []byte("small"), 0644); err != nil {
		t.Fatal(err)
	}
	r := NewLogRotator(file, RotationConfig{
		MaxFileSize:   1024,
		RetentionDays: 7,
		MaxFiles:      20,
		CheckInterval: time.Hour,
	})
	if err := r.CheckAndRotate(); err != nil {
		t.Fatalf("CheckAndRotate below threshold: %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Error("file below threshold should not be rotated")
	}

	notDir := filepath.Join(file, "child.log")
	if runtime.GOOS != "windows" {
		if err := NewLogRotator(notDir, DefaultRotationConfig()).CheckAndRotate(); err == nil {
			t.Error("CheckAndRotate should fail with ENOTDIR")
		}
	}
}

func TestCleanRetentionReadDirError(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "missing", "app.log")
	r := NewLogRotator(missingDir, DefaultRotationConfig())
	if err := r.CleanRetention(); err == nil {
		t.Error("CleanRetention should fail when the parent dir is missing")
	}

	file := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	r = NewLogRotator(filepath.Join(file, "child.log"), DefaultRotationConfig())
	if err := r.CleanRetention(); err == nil {
		t.Error("CleanRetention should fail with ENOTDIR")
	}
}

func TestLogRotatorStartPeriodicAndIntervalFallback(t *testing.T) {
	newTempLogger(t)

	dir := t.TempDir()
	oldPath := filepath.Join(dir, "20200101.log")
	if err := os.WriteFile(oldPath, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -30)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}

	cfg := RotationConfig{
		MaxFileSize:   50 * 1024 * 1024,
		RetentionDays: 7,
		MaxFiles:      20,
		CheckInterval: 10 * time.Millisecond,
	}
	r := NewLogRotator(dir, cfg)
	// NewLogRotator pre-creates stopCh, so release it first to let Start launch the loop.
	r.Stop()
	r.Start()
	time.Sleep(80 * time.Millisecond)
	r.Stop()
	time.Sleep(20 * time.Millisecond)
	if _, err := os.Stat(oldPath); err == nil {
		t.Error("periodic check should have removed the expired log")
	}

	// A non-positive interval falls back to the default inside the goroutine.
	r2 := NewLogRotator(dir, RotationConfig{})
	r2.Stop()
	r2.Start()
	time.Sleep(20 * time.Millisecond)
	r2.Stop()
}
