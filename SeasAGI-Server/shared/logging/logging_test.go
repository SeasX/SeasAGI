package logging

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 日志写入 <base>/<appName>/YYYY-MM-DD.log，格式与拆分前一致；不同服务互不干扰。
func TestServiceWritesPerAppDailyFile(t *testing.T) {
	base := t.TempDir()
	a, b := New("platform-api"), New("relay-gateway")
	for _, s := range []*Service{a, b} {
		if err := s.Init(base); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
	}
	if err := a.Log("INFO", "hello", map[string]string{"b": "2", "a": "1"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Logger().Warning("relay"); err != nil {
		t.Fatal(err)
	}

	day := time.Now().UTC().Format("2006-01-02")
	got, err := os.ReadFile(filepath.Join(base, "platform-api", day+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.TrimSpace(string(got)); !strings.HasSuffix(line, " | INFO | hello | a=1 | b=2") {
		t.Fatalf("unexpected line %q", line)
	}
	if got, _ := os.ReadFile(filepath.Join(base, "relay-gateway", day+".log")); !strings.Contains(string(got), " | WARNING | relay") {
		t.Fatalf("relay log = %q", got)
	}
	if a.LogPath() != base || a.LogFilePath() != filepath.Join(base, "platform-api") {
		t.Fatalf("paths = %q %q", a.LogPath(), a.LogFilePath())
	}
}

// 重复 Init 不会切换目录（与原实现一致）。
func TestInitIsIdempotent(t *testing.T) {
	s := New("svc")
	first, second := t.TempDir(), t.TempDir()
	if err := s.Init(first); err != nil {
		t.Fatal(err)
	}
	if err := s.Init(second); err != nil {
		t.Fatal(err)
	}
	if s.LogPath() != first {
		t.Fatalf("LogPath = %q, want %q", s.LogPath(), first)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// 文件按天滚动：把已打开文件的 day 改成过去日期后，下一次写入应重开当天文件。
func TestRotateOnDayChange(t *testing.T) {
	dir := t.TempDir()
	s := New("svc")
	if err := s.Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Log("INFO", "first"); err != nil {
		t.Fatalf("Log failed: %v", err)
	}
	todayFile := filepath.Join(dir, "svc", time.Now().UTC().Format("2006-01-02")+".log")
	// Windows cannot delete a file that is still open, so there the
	// logger is closed first to release the handle; the day rewind
	// below still drives the rotation on the next write.
	if runtime.GOOS == "windows" {
		if err := s.Close(); err != nil {
			t.Fatalf("close current log failed: %v", err)
		}
	}
	if err := os.Remove(todayFile); err != nil {
		t.Fatalf("remove current log failed: %v", err)
	}
	l := s.Logger()
	l.mu.Lock()
	l.day = "1999-01-01"
	l.mu.Unlock()
	if err := s.Log("INFO", "second"); err != nil {
		t.Fatalf("Log after rotate failed: %v", err)
	}
	data, err := os.ReadFile(todayFile)
	if err != nil {
		t.Fatalf("read rotated log failed: %v", err)
	}
	if content := string(data); !strings.Contains(content, "second") || strings.Contains(content, "first") {
		t.Fatalf("expected reopened file to contain only new entry:\n%s", content)
	}
}

// write 在滚动打开新文件失败时返回错误。
func TestRotateOpenFileError(t *testing.T) {
	dir := t.TempDir()
	s := New("svc")
	if err := s.Init(dir); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Log("INFO", "first"); err != nil {
		t.Fatalf("Log failed: %v", err)
	}
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker failed: %v", err)
	}
	l := s.Logger()
	l.mu.Lock()
	l.dir = filepath.Join(blocker, "sub")
	l.day = "1999-01-01"
	l.mu.Unlock()
	if err := s.Log("INFO", "second"); err == nil {
		t.Fatal("expected error when rotating into an unwritable directory")
	}
}
