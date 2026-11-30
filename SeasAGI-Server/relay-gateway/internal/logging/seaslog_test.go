package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resetLogging 清空全局日志状态，测试结束后再次清理，避免用例相互影响。
func resetLogging(t *testing.T) {
	t.Helper()
	cleanup := func() {
		_ = Close()
		globalMu.Lock()
		logger = nil
		baseDir = ""
		globalMu.Unlock()
	}
	cleanup()
	t.Cleanup(cleanup)
}

// readLogFile 读取当天日志文件内容。
func readLogFile(t *testing.T, dir string) string {
	t.Helper()
	day := time.Now().UTC().Format("2006-01-02")
	data, err := os.ReadFile(filepath.Join(dir, appName, day+".log"))
	if err != nil {
		t.Fatalf("read log file failed: %v", err)
	}
	return string(data)
}

// fileLogger 上的级别方法同样可用（历史公开 API 兼容）。
func TestFileLoggerLevelMethods(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	l := Logger()
	calls := []struct {
		name string
		fn   func(string, ...map[string]string) error
	}{
		{"m-info", l.Info},
		{"m-error", l.Error},
		{"m-warning", l.Warning},
		{"m-debug", l.Debug},
		{"m-notice", l.Notice},
		{"m-critical", l.Critical},
		{"m-alert", l.Alert},
		{"m-emergency", l.Emergency},
	}
	for _, c := range calls {
		if err := c.fn(c.name); err != nil {
			t.Fatalf("logger method %s failed: %v", c.name, err)
		}
	}
	content := readLogFile(t, dir)
	for _, c := range calls {
		if !strings.Contains(content, c.name) {
			t.Fatalf("log content missing %q:\n%s", c.name, content)
		}
	}
}

// Init 必须建立日志目录，并且重复调用保持幂等。
func TestInitCreatesDirAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)

	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if LogPath() != dir {
		t.Fatalf("LogPath = %q, want %q", LogPath(), dir)
	}
	if Logger() == nil {
		t.Fatal("Logger should not be nil after Init")
	}
	wantPath := filepath.Join(dir, appName)
	if LogFilePath() != wantPath {
		t.Fatalf("LogFilePath = %q, want %q", LogFilePath(), wantPath)
	}
	if err := Init(dir); err != nil {
		t.Fatalf("second Init should be a no-op, got %v", err)
	}
}

// Init 在无法创建目录时必须返回错误。
func TestInitCreateDirError(t *testing.T) {
	resetLogging(t)
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker file failed: %v", err)
	}
	if err := Init(blocker); err == nil {
		t.Fatal("Init should fail when the base dir cannot be created")
	}
	if Logger() != nil {
		t.Fatal("Logger should stay nil after failed Init")
	}
}

// 各级别日志写入当天文件，context 键按字典序输出。
func TestLogLevelsWriteToDailyFile(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if err := Info("hello"); err != nil {
		t.Fatalf("Info failed: %v", err)
	}
	if err := Info("with ctx", map[string]string{"b": "2", "a": "1"}); err != nil {
		t.Fatalf("Info with context failed: %v", err)
	}
	if err := Info("nil ctx", nil); err != nil {
		t.Fatalf("Info with nil context failed: %v", err)
	}
	if err := Error("boom"); err != nil {
		t.Fatalf("Error failed: %v", err)
	}
	if err := Warning("careful"); err != nil {
		t.Fatalf("Warning failed: %v", err)
	}
	if err := Debug("detail"); err != nil {
		t.Fatalf("Debug failed: %v", err)
	}
	if err := Notice("note"); err != nil {
		t.Fatalf("Notice failed: %v", err)
	}
	if err := Critical("critical"); err != nil {
		t.Fatalf("Critical failed: %v", err)
	}
	if err := Alert("alert"); err != nil {
		t.Fatalf("Alert failed: %v", err)
	}
	if err := Emergency("emergency"); err != nil {
		t.Fatalf("Emergency failed: %v", err)
	}
	if err := Infof("n=%d", 1); err != nil {
		t.Fatalf("Infof failed: %v", err)
	}
	if err := Errorf("n=%d", 2); err != nil {
		t.Fatalf("Errorf failed: %v", err)
	}
	if err := Warningf("n=%d", 3); err != nil {
		t.Fatalf("Warningf failed: %v", err)
	}
	if err := Debugf("n=%d", 4); err != nil {
		t.Fatalf("Debugf failed: %v", err)
	}

	content := readLogFile(t, dir)
	for _, want := range []string{
		"| INFO | hello",
		"| INFO | with ctx | a=1 | b=2",
		"| INFO | nil ctx",
		"| ERROR | boom",
		"| WARNING | careful",
		"| DEBUG | detail",
		"| NOTICE | note",
		"| CRITICAL | critical",
		"| ALERT | alert",
		"| EMERGENCY | emergency",
		"| INFO | n=1",
		"| ERROR | n=2",
		"| WARNING | n=3",
		"| DEBUG | n=4",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("log content missing %q:\n%s", want, content)
		}
	}
}

// 跨天时 rotate 关闭旧文件并重新打开当天的文件。
func TestRotateOnDayChange(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if err := Info("first"); err != nil {
		t.Fatalf("Info failed: %v", err)
	}

	// 删除当天文件并伪造过期的 day，下一次写入应重新创建文件。
	todayFile := filepath.Join(dir, appName, time.Now().UTC().Format("2006-01-02")+".log")
	if err := os.Remove(todayFile); err != nil {
		t.Fatalf("remove current log failed: %v", err)
	}
	l := Logger()
	l.mu.Lock()
	l.day = "1999-01-01"
	l.mu.Unlock()

	if err := Info("second"); err != nil {
		t.Fatalf("Info after rotate failed: %v", err)
	}
	content := readLogFile(t, dir)
	if !strings.Contains(content, "second") || strings.Contains(content, "first") {
		t.Fatalf("expected reopened file to contain only new entry:\n%s", content)
	}
}

// rotate 无法打开新文件时 write 返回错误。
func TestRotateOpenFileError(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if err := Info("first"); err != nil {
		t.Fatalf("Info failed: %v", err)
	}

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker failed: %v", err)
	}
	l := Logger()
	l.mu.Lock()
	l.dir = filepath.Join(blocker, "sub")
	l.day = "1999-01-01"
	l.mu.Unlock()

	if err := Info("second"); err == nil {
		t.Fatal("expected error when rotating into an unwritable directory")
	}
}

// Close 在未初始化与重复调用时都安全返回 nil。
func TestCloseWithoutInitAndTwice(t *testing.T) {
	resetLogging(t)
	if err := Close(); err != nil {
		t.Fatalf("Close before init = %v, want nil", err)
	}

	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	// 尚未写入文件时 file == nil，Close 直接返回 nil。
	if err := Close(); err != nil {
		t.Fatalf("Close without open file = %v, want nil", err)
	}
	if err := Info("x"); err != nil {
		t.Fatalf("Info failed: %v", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("first Close = %v, want nil", err)
	}
	if err := Close(); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

// Fatal/Fatalf 以 EMERGENCY 级别记录后调用退出钩子。
func TestFatalAndFatalf(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	var exits []int
	orig := exitProcess
	exitProcess = func(code int) { exits = append(exits, code) }
	t.Cleanup(func() { exitProcess = orig })

	Fatal("fatal message")
	Fatalf("fatalf %d", 7)

	if len(exits) != 2 || exits[0] != 1 || exits[1] != 1 {
		t.Fatalf("exit codes = %v, want [1 1]", exits)
	}
	content := readLogFile(t, dir)
	if !strings.Contains(content, "| EMERGENCY | fatal message") {
		t.Fatalf("missing fatal message:\n%s", content)
	}
	if !strings.Contains(content, "| EMERGENCY | fatalf 7") {
		t.Fatalf("missing fatalf message:\n%s", content)
	}
}

// 未显式 Init 时自动初始化；主路径不可写回退到临时目录。
func TestLogWithoutInitFallsBackToTemp(t *testing.T) {
	resetLogging(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	if err := Info("auto init"); err != nil {
		t.Fatalf("Info with auto init failed: %v", err)
	}
	if Logger() == nil {
		t.Fatal("logger should be auto-initialized")
	}
	// 非 root 环境无法创建 /var/log/seasagi，应回退到 $TMPDIR/seasagi-logs。
	fallback := filepath.Join(tmp, "seasagi-logs")
	if got := LogPath(); got != fallback && got != "/var/log/seasagi" {
		t.Fatalf("LogPath = %q, want %q or /var/log/seasagi", got, fallback)
	}
}

// 主路径和临时目录都不可写时 logAt 返回 "logger unavailable"。
func TestLogAtUnavailable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can always create /var/log/seasagi")
	}
	resetLogging(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker failed: %v", err)
	}
	// 让 os.TempDir 指向一个无法创建目录的位置。
	t.Setenv("TMPDIR", filepath.Join(blocker, "tmp"))

	if err := Info("boom"); err == nil {
		t.Fatal("expected error when logger cannot be initialized")
	}
	if Logger() != nil {
		t.Fatal("logger should stay nil when initialization fails")
	}
	if LogFilePath() != filepath.Join("", appName) {
		t.Fatalf("LogFilePath = %q", LogFilePath())
	}
}
