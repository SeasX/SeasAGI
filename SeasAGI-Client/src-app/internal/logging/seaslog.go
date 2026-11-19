// Package logging provides the client's built-in logger.
//
// Note: the original implementation depended on an unpublished private module, github.com/SeasX/SeasLog4Go,
// replaced in go.mod with a developer's local absolute path, so external contributors could not reproduce the build.
// It is now implemented with the standard library, writing daily files to <baseLogDir>/client/YYYY-MM-DD.log,
// while keeping the public API (Init / Logger / Close / LogDir / level methods) compatible.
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

const clientLoggerName = "client"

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

// Init initializes the global logger. When baseLogDir is empty, it defaults to ~/.seasagi/logs.
func Init(baseLogDir string) error {
	globalMu.Lock()
	defer globalMu.Unlock()

	if logger != nil {
		return nil
	}
	if baseLogDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = os.TempDir()
		}
		baseLogDir = filepath.Join(home, ".seasagi", "logs")
	}
	dir := filepath.Join(baseLogDir, clientLoggerName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}
	baseDir = baseLogDir
	logger = &fileLogger{dir: dir}
	return nil
}

// Logger returns the underlying logger (nil when not initialized).
func Logger() *fileLogger {
	globalMu.Lock()
	defer globalMu.Unlock()
	return logger
}

// Close closes the current log file handle. Later writes automatically reopen the file.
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

// LogDir returns the directory containing the daily log files, used by log retention/cleanup policies.
func LogDir() string {
	ensureInit()
	return filepath.Join(LogPath(), clientLoggerName)
}

// LogFilePath returns the log directory of the current service (preserving the legacy return semantics).
func LogFilePath() string {
	return LogDir()
}

func ensureInit() {
	globalMu.Lock()
	need := logger == nil
	globalMu.Unlock()
	if !need {
		return
	}
	if err := Init(""); err != nil {
		// Fall back to the temp directory when the main path is not writable, so no logs are lost.
		_ = Init(filepath.Join(os.TempDir(), "seasagi-logs"))
	}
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

	now := time.Now()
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
	ensureInit()
	l := Logger()
	if l == nil {
		return fmt.Errorf("logger unavailable")
	}
	return l.write(level, msg, context...)
}

// --- Convenience wrappers (signatures match the legacy implementation) ---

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
	os.Exit(1)
}

// Fatalf formats the message, logs it at EMERGENCY level, and exits.
func Fatalf(format string, args ...any) {
	Fatal(fmt.Sprintf(format, args...))
}

func Infof(format string, args ...any) error    { return Info(fmt.Sprintf(format, args...)) }
func Errorf(format string, args ...any) error   { return Error(fmt.Sprintf(format, args...)) }
func Warningf(format string, args ...any) error { return Warning(fmt.Sprintf(format, args...)) }
func Debugf(format string, args ...any) error   { return Debug(fmt.Sprintf(format, args...)) }
