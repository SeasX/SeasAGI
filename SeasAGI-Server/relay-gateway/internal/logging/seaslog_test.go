package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resetLogging clears the global logging state, cleaning up again after the test to keep cases independent.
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

// readLogFile reads the content of the current day's log file.
func readLogFile(t *testing.T, dir string) string {
	t.Helper()
	day := time.Now().UTC().Format("2006-01-02")
	data, err := os.ReadFile(filepath.Join(dir, appName, day+".log"))
	if err != nil {
		t.Fatalf("read log file failed: %v", err)
	}
	return string(data)
}

// The level helpers on fileLogger work as well (legacy public API compatibility).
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

// Init must create the log directory, and repeated calls stay idempotent.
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

// Init must return an error when the directory cannot be created.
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

// Logs of every level go to the current day's file, with context keys emitted in lexicographic order.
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

// When the day rolls over, rotate closes the old file and reopens the current day's file.
func TestRotateOnDayChange(t *testing.T) {
	dir := t.TempDir()
	resetLogging(t)
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if err := Info("first"); err != nil {
		t.Fatalf("Info failed: %v", err)
	}

	// Delete the current day's file and fake an expired day; the next write should recreate the file.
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

// write returns an error when rotate cannot open the new file.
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

// Close safely returns nil both before initialization and on repeated calls.
func TestCloseWithoutInitAndTwice(t *testing.T) {
	resetLogging(t)
	if err := Close(); err != nil {
		t.Fatalf("Close before init = %v, want nil", err)
	}

	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	// Before anything is written to the file, file == nil and Close returns nil directly.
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

// Fatal/Fatalf log at EMERGENCY level and then invoke the exit hook.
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

// Auto-initializes when Init was not called; falls back to a temp directory when the primary path is not writable.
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
	// In a non-root environment /var/log/seasagi cannot be created, so it should fall back to $TMPDIR/seasagi-logs.
	fallback := filepath.Join(tmp, "seasagi-logs")
	if got := LogPath(); got != fallback && got != "/var/log/seasagi" {
		t.Fatalf("LogPath = %q, want %q or /var/log/seasagi", got, fallback)
	}
}

// logAt returns "logger unavailable" when neither the primary path nor the temp directory is writable.
func TestLogAtUnavailable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can always create /var/log/seasagi")
	}
	resetLogging(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker failed: %v", err)
	}
	// Point os.TempDir at a location where no directory can be created.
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
