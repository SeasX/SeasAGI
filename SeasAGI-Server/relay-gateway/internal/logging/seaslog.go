// Package logging provides the built-in logger for the community edition.
//
// Note: the original implementation depended on the unpublished private module github.com/SeasX/SeasLog4Go,
// replaced in go.mod with a developer's local absolute path, preventing external contributors from reproducing the build.
// It is now implemented with the standard library, writing per-day files to <baseLogDir>/<appName>/YYYY-MM-DD.log,
// while keeping the public API (Init / Logger / Close / level methods) compatible.
package logging

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const appName = "relay-gateway"

type fileLogger struct {
	mu   sync.Mutex
	dir  string
	day  string
	file *os.File
	out  *log.Logger
}

var (
	globalMu sync.Mutex
	logger   *fileLogger
	baseDir  string
)

// exitProcess terminates the process after a fatal log. It is a package-level
// variable only so tests can observe Fatal/Fatalf without exiting; production
// behavior is unchanged (defaults to os.Exit).
var exitProcess = os.Exit

// Init initializes the global logger. When baseLogDir is empty, it defaults to /var/log/seasagi.
func Init(baseLogDir string) error {
	globalMu.Lock()
	defer globalMu.Unlock()

	if logger != nil {
		return nil
	}
	if baseLogDir == "" {
		baseLogDir = "/var/log/seasagi"
	}
	dir := filepath.Join(baseLogDir, appName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}
	baseDir = baseLogDir
	logger = &fileLogger{dir: dir}
	return nil
}

// Logger returns the underlying logger (nil if not initialized).
func Logger() *fileLogger {
	globalMu.Lock()
	defer globalMu.Unlock()
	return logger
}

// Close closes the current log file handle.
func Close() error {
	l := Logger()
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	l.out = nil
	l.day = ""
	return err
}

// LogPath returns the log root directory.
func LogPath() string {
	globalMu.Lock()
	defer globalMu.Unlock()
	return baseDir
}

func ensureInit() {
	globalMu.Lock()
	need := logger == nil
	globalMu.Unlock()
	if !need {
		return
	}
	if err := Init(""); err != nil {
		// Fall back to the temp directory when the primary path is not writable, so logs are not lost.
		_ = Init(filepath.Join(os.TempDir(), "seasagi-logs"))
	}
}

func current() *fileLogger {
	ensureInit()
	return Logger()
}

func (l *fileLogger) rotate(day string) error {
	if l.file != nil && l.day == day {
		return nil
	}
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
		l.out = nil
	}
	f, err := os.OpenFile(filepath.Join(l.dir, day+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	l.file = f
	l.day = day
	l.out = log.New(f, "", 0)
	return nil
}

func (l *fileLogger) write(level, msg string, context ...map[string]string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now().UTC()
	if err := l.rotate(now.Format("2006-01-02")); err != nil {
		fmt.Fprintf(os.Stderr, "logging: %v\n", err)
		return err
	}

	var b strings.Builder
	b.WriteString(now.Format("2006-01-02 15:04:05"))
	b.WriteString(" | ")
	b.WriteString(level)
	b.WriteString(" | ")
	b.WriteString(msg)
	if len(context) > 0 && context[0] != nil {
		keys := make([]string, 0, len(context[0]))
		for k := range context[0] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(" | ")
			b.WriteString(k)
			b.WriteString("=")
			b.WriteString(context[0][k])
		}
	}
	return l.out.Output(1, b.String())
}

func (l *fileLogger) Info(msg string, context ...map[string]string) error {
	return l.write("INFO", msg, context...)
}
func (l *fileLogger) Error(msg string, context ...map[string]string) error {
	return l.write("ERROR", msg, context...)
}
func (l *fileLogger) Warning(msg string, context ...map[string]string) error {
	return l.write("WARNING", msg, context...)
}
func (l *fileLogger) Debug(msg string, context ...map[string]string) error {
	return l.write("DEBUG", msg, context...)
}
func (l *fileLogger) Notice(msg string, context ...map[string]string) error {
	return l.write("NOTICE", msg, context...)
}
func (l *fileLogger) Critical(msg string, context ...map[string]string) error {
	return l.write("CRITICAL", msg, context...)
}
func (l *fileLogger) Alert(msg string, context ...map[string]string) error {
	return l.write("ALERT", msg, context...)
}
func (l *fileLogger) Emergency(msg string, context ...map[string]string) error {
	return l.write("EMERGENCY", msg, context...)
}

func logAt(level, msg string, context ...map[string]string) error {
	l := current()
	if l == nil {
		return fmt.Errorf("logger unavailable")
	}
	return l.write(level, msg, context...)
}

// --- Convenience wrappers (signatures match the old implementation) ---

func Info(msg string, context ...map[string]string) error  { return logAt("INFO", msg, context...) }
func Error(msg string, context ...map[string]string) error { return logAt("ERROR", msg, context...) }
func Warning(msg string, context ...map[string]string) error {
	return logAt("WARNING", msg, context...)
}
func Debug(msg string, context ...map[string]string) error  { return logAt("DEBUG", msg, context...) }
func Notice(msg string, context ...map[string]string) error { return logAt("NOTICE", msg, context...) }
func Critical(msg string, context ...map[string]string) error {
	return logAt("CRITICAL", msg, context...)
}
func Alert(msg string, context ...map[string]string) error { return logAt("ALERT", msg, context...) }
func Emergency(msg string, context ...map[string]string) error {
	return logAt("EMERGENCY", msg, context...)
}

// Fatal logs at EMERGENCY level and then exits the process.
func Fatal(msg string) {
	_ = Emergency(msg)
	_ = Close()
	exitProcess(1)
}

// Fatalf logs at EMERGENCY level after formatting and then exits.
func Fatalf(format string, args ...any) {
	Fatal(fmt.Sprintf(format, args...))
}

func Infof(format string, args ...any) error    { return Info(fmt.Sprintf(format, args...)) }
func Errorf(format string, args ...any) error   { return Error(fmt.Sprintf(format, args...)) }
func Warningf(format string, args ...any) error { return Warning(fmt.Sprintf(format, args...)) }
func Debugf(format string, args ...any) error   { return Debug(fmt.Sprintf(format, args...)) }

// LogFilePath returns the log directory of the current service.
func LogFilePath() string {
	ensureInit()
	return filepath.Join(LogPath(), appName)
}
