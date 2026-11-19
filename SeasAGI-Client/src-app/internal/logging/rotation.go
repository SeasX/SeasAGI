package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// RotationConfig is the log rotation configuration.
type RotationConfig struct {
	MaxFileSize   int64         // maximum size per file in bytes (default 50MB)
	RetentionDays int           // retention days (default 7)
	MaxFiles      int           // maximum number of files (default 20)
	CheckInterval time.Duration // check interval (default 60s)
}

// DefaultRotationConfig is the default rotation configuration.
func DefaultRotationConfig() RotationConfig {
	return RotationConfig{
		MaxFileSize:   50 * 1024 * 1024, // 50MB
		RetentionDays: 7,
		MaxFiles:      20,
		CheckInterval: 60 * time.Second,
	}
}

// LogRotator is a log rotator.
//
// Two modes are supported:
//   - Single-file mode: logPath points to a log file (e.g. app.log), which is renamed for rotation once it exceeds MaxFileSize.
//   - Directory mode: logPath points to a log directory (e.g. ~/.seasagi/logs/client),
//     where the writer rolls files daily (YYYYMMDD.log) and this rotator only handles the retention policy.
type LogRotator struct {
	mu      sync.Mutex
	config  RotationConfig
	logPath string
	stopCh  chan struct{}
}

// NewLogRotator creates a log rotator. logPath can be a log file or a log directory.
func NewLogRotator(logPath string, config RotationConfig) *LogRotator {
	return &LogRotator{
		config:  config,
		logPath: logPath,
		stopCh:  make(chan struct{}),
	}
}

// Config returns a copy of the current configuration.
func (r *LogRotator) Config() RotationConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.config
}

// UpdateConfig updates the configuration. If Start() is running its timer, the new CheckInterval takes effect on the next loop.
func (r *LogRotator) UpdateConfig(config RotationConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if config.MaxFileSize <= 0 {
		config.MaxFileSize = r.config.MaxFileSize
	}
	if config.RetentionDays <= 0 {
		config.RetentionDays = r.config.RetentionDays
	}
	if config.MaxFiles <= 0 {
		config.MaxFiles = r.config.MaxFiles
	}
	if config.CheckInterval <= 0 {
		config.CheckInterval = r.config.CheckInterval
	}
	r.config = config
}

// LogPath returns the managed log file or directory path.
func (r *LogRotator) LogPath() string {
	return r.logPath
}

// TotalSize returns the current total bytes of the managed logs. In directory mode it counts all *.log in the directory.
func (r *LogRotator) TotalSize() (int64, error) {
	info, err := os.Stat(r.logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return info.Size(), nil
	}
	var total int64
	entries, err := os.ReadDir(r.logPath)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		total += fi.Size()
	}
	return total, nil
}

// CheckAndRotate checks the current log file size and rotates if necessary.
// In directory mode logs are rolled daily by the writer, so this method only performs retention cleanup.
func (r *LogRotator) CheckAndRotate() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	info, err := os.Stat(r.logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat log file: %w", err)
	}

	if info.IsDir() {
		return r.cleanRetentionLocked()
	}

	if info.Size() < r.config.MaxFileSize {
		return nil
	}

	// Rotate: rename to app.YYYY-MM-DD_HHmmss.log
	timestamp := time.Now().Format("2006-01-02_150405")
	dir := filepath.Dir(r.logPath)
	ext := filepath.Ext(r.logPath)
	base := strings.TrimSuffix(filepath.Base(r.logPath), ext)
	rotatedPath := filepath.Join(dir, fmt.Sprintf("%s.%s%s", base, timestamp, ext))

	if err := os.Rename(r.logPath, rotatedPath); err != nil {
		return fmt.Errorf("rotate log: %w", err)
	}

	return nil
}

// CleanRetention removes old logs based on retention days and the maximum number of files.
func (r *LogRotator) CleanRetention() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cleanRetentionLocked()
}

// cleanRetentionLocked performs retention cleanup. The caller must hold the lock.
func (r *LogRotator) cleanRetentionLocked() error {
	dir := filepath.Dir(r.logPath)
	ext := filepath.Ext(r.logPath)
	prefix := strings.TrimSuffix(filepath.Base(r.logPath), ext) + "."

	// Directory mode: all *.log in the directory are candidates (logs are rolled daily with no common prefix).
	if info, err := os.Stat(r.logPath); err == nil && info.IsDir() {
		dir = r.logPath
		ext = ".log"
		prefix = ""
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read log dir: %w", err)
	}

	type fileInfo struct {
		Path    string
		ModTime time.Time
	}
	var files []fileInfo

	cutoff := time.Now().AddDate(0, 0, -r.config.RetentionDays)
	var errs []error

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ext) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		// Clean up by retention days
		if info.ModTime().Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				errs = append(errs, fmt.Errorf("remove expired log %s: %w", name, err))
			}
			continue
		}
		files = append(files, fileInfo{Path: filepath.Join(dir, name), ModTime: info.ModTime()})
	}

	// Clean up by maximum file count (keep the newest MaxFiles files)
	if len(files) > r.config.MaxFiles {
		sort.Slice(files, func(i, j int) bool {
			return files[i].ModTime.Before(files[j].ModTime)
		})
		excess := len(files) - r.config.MaxFiles
		for i := 0; i < excess; i++ {
			if err := os.Remove(files[i].Path); err != nil {
				errs = append(errs, fmt.Errorf("remove excess log %s: %w", files[i].Path, err))
			}
		}
	}

	return errors.Join(errs...)
}

// Start begins the periodic check. Repeated calls (before Stop) will not start multiple goroutines.
func (r *LogRotator) Start() {
	r.mu.Lock()
	if r.stopCh != nil { // already running
		r.mu.Unlock()
		return
	}
	// Create a new stopCh on every Start to prevent the goroutine from blocking forever
	// on a nil channel and leaking after Stop→Start.
	r.stopCh = make(chan struct{})
	stopCh := r.stopCh
	r.mu.Unlock()

	go func() {
		for {
			// Re-read the interval on each loop so that CheckInterval changes made by UpdateConfig
			// take effect in the next cycle.
			interval := r.Config().CheckInterval
			if interval <= 0 {
				interval = DefaultRotationConfig().CheckInterval
			}
			timer := time.NewTimer(interval)
			select {
			case <-timer.C:
				if err := r.CheckAndRotate(); err != nil {
					Errorf("log rotation failed: %v", err)
				}
				if err := r.CleanRetention(); err != nil {
					Errorf("log retention cleanup failed: %v", err)
				}
			case <-stopCh:
				timer.Stop()
				return
			}
		}
	}()
}

// Stop stops the periodic check. Idempotent.
func (r *LogRotator) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopCh == nil {
		return
	}
	close(r.stopCh)
	r.stopCh = nil
}
