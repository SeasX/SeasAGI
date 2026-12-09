package trace

import (
	"database/sql"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
	"github.com/SeasAGI/SeasAGI-Server/shared/timeutil"
)

type Record struct {
	TraceID    string `json:"trace_id"`
	UserID     string `json:"user_id"`
	DeviceID   string `json:"device_id"`
	TenantID   string `json:"tenant_id"`
	ChannelID  string `json:"channel_id"`
	Model      string `json:"model"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int    `json:"latency_ms"`
	ClientIP   string `json:"client_ip"`
	CreatedAt  string `json:"created_at"`
}

var (
	storeOnce sync.Once
	store     *TraceStore
)

// openSQLiteFn is a package-level seam over openSQLite so tests can simulate
// driver open failures. Production always uses openSQLite.
var openSQLiteFn = openSQLite

const (
	// traceBatchSize, once reached, immediately wakes the writer goroutine to avoid unbounded buffer growth.
	traceBatchSize = 256
	// traceBatchWindow is the maximum delay for background batch persistence.
	traceBatchWindow = 200 * time.Millisecond
)

type TraceStore struct {
	mu     sync.Mutex
	db     *sql.DB
	ownsDB bool // true only for the InitStore-created store, which owns its database handle
	buf    []Record
	wake   chan struct{}
	stop   chan struct{}
	done   chan struct{}
}

func InitStore(dbPath string) {
	storeOnce.Do(func() {
		db, err := openSQLiteFn(dbPath)
		if err != nil {
			logging.Errorf("trace store open error: %v", err)
			return
		}
		if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS trace_records (
			trace_id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			device_id TEXT NOT NULL DEFAULT '',
			tenant_id TEXT NOT NULL DEFAULT 'default',
			channel_id TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			method TEXT NOT NULL DEFAULT '',
			path TEXT NOT NULL DEFAULT '',
			status_code INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			client_ip TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`); err != nil {
			logging.Errorf("trace store init error: %v", err)
			return
		}
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_trace_user ON trace_records(user_id, created_at)`); err != nil {
			logging.Errorf("trace store init error: %v", err)
		}
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_trace_device ON trace_records(device_id, created_at)`); err != nil {
			logging.Errorf("trace store init error: %v", err)
		}
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_trace_tenant ON trace_records(tenant_id, created_at)`); err != nil {
			logging.Errorf("trace store init error: %v", err)
		}
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_trace_time ON trace_records(created_at)`); err != nil {
			logging.Errorf("trace store init error: %v", err)
		}
		s := &TraceStore{
			db:     db,
			ownsDB: true,
			wake:   make(chan struct{}, 1),
			stop:   make(chan struct{}),
			done:   make(chan struct{}),
		}
		store = s
		go s.writeLoop()
	})
}

func GetStore() *TraceStore {
	return store
}

// Insert only places the record into an in-memory buffer; a background goroutine writes them in batches.
// Individual requests no longer create a goroutine or commit transactions separately, avoiding per-row fsync.
func (s *TraceStore) Insert(rec Record) {
	if s == nil || s.db == nil {
		return
	}
	s.mu.Lock()
	s.buf = append(s.buf, rec)
	full := len(s.buf) >= traceBatchSize
	s.mu.Unlock()
	if full {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *TraceStore) writeLoop() {
	defer close(s.done)
	ticker := time.NewTicker(traceBatchWindow)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			_ = s.Flush()
			return
		case <-ticker.C:
			if err := s.Flush(); err != nil {
				logging.Errorf("trace flush error: %v", err)
			}
		case <-s.wake:
			if err := s.Flush(); err != nil {
				logging.Errorf("trace flush error: %v", err)
			}
		}
	}
}

// Flush writes the buffer in a single transaction; it is called implicitly before queries to guarantee read-your-writes.
func (s *TraceStore) Flush() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *TraceStore) flushLocked() error {
	if len(s.buf) == 0 {
		return nil
	}
	batch := s.buf
	s.buf = nil

	tx, err := s.db.Begin()
	if err != nil {
		s.buf = batch
		return err
	}
	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO trace_records (trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		s.buf = batch
		return err
	}
	for _, rec := range batch {
		if _, err := stmt.Exec(rec.TraceID, rec.UserID, rec.DeviceID, rec.TenantID, rec.ChannelID, rec.Model, rec.Method, rec.Path, rec.StatusCode, rec.LatencyMs, rec.ClientIP, rec.CreatedAt); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			s.buf = append(batch, s.buf...)
			return err
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		s.buf = append(batch, s.buf...)
		return err
	}
	return nil
}

// Close stops background writes and persists remaining records. Mainly used for tests and graceful shutdown.
func (s *TraceStore) Close() {
	if s == nil {
		return
	}
	select {
	case <-s.stop:
		return
	default:
		close(s.stop)
	}
	<-s.done
	// The writer goroutine has stopped and flushed. If this store owns its
	// database (created by InitStore), release the handle too — otherwise
	// the SQLite file stays open, which blocks directory removal on
	// Windows. Stores that share a database owned by someone else (the
	// test helpers do this on purpose) must not close it.
	if s.ownsDB && s.db != nil {
		_ = s.db.Close()
	}
}

func (s *TraceStore) QueryByTraceID(traceID string) (*Record, error) {
	if s == nil || s.db == nil {
		return nil, sql.ErrNoRows
	}
	_ = s.Flush()
	var rec Record
	err := s.db.QueryRow(`SELECT trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at FROM trace_records WHERE trace_id = ?`, traceID).Scan(&rec.TraceID, &rec.UserID, &rec.DeviceID, &rec.TenantID, &rec.ChannelID, &rec.Model, &rec.Method, &rec.Path, &rec.StatusCode, &rec.LatencyMs, &rec.ClientIP, &rec.CreatedAt)
	if err != nil {
		return nil, err
	}
	// Compatible with legacy RFC3339 data: normalized to SQLite time format on read.
	rec.CreatedAt = timeutil.Normalize(rec.CreatedAt)
	return &rec, nil
}

func (s *TraceStore) QueryByUserID(userID string, limit int) ([]Record, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	_ = s.Flush()
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at FROM trace_records WHERE user_id = ? ORDER BY created_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

func (s *TraceStore) QueryByDeviceID(deviceID string, limit int) ([]Record, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	_ = s.Flush()
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at FROM trace_records WHERE device_id = ? ORDER BY created_at DESC LIMIT ?`, deviceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

func (s *TraceStore) QueryRecent(limit int) ([]Record, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	_ = s.Flush()
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT trace_id, user_id, device_id, tenant_id, channel_id, model, method, path, status_code, latency_ms, client_ip, created_at FROM trace_records ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

// PurgeBefore deletes traces older than the specified time.
// Comparison uses datetime() to handle data mixing legacy RFC3339 and SQLite space-separated formats.
func (s *TraceStore) PurgeBefore(before time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	_ = s.Flush()
	result, err := s.db.Exec(`DELETE FROM trace_records WHERE datetime(created_at) < datetime(?)`, timeutil.FormatSQLite(before))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func scanRecords(rows *sql.Rows) ([]Record, error) {
	items := make([]Record, 0)
	for rows.Next() {
		var rec Record
		if err := rows.Scan(&rec.TraceID, &rec.UserID, &rec.DeviceID, &rec.TenantID, &rec.ChannelID, &rec.Model, &rec.Method, &rec.Path, &rec.StatusCode, &rec.LatencyMs, &rec.ClientIP, &rec.CreatedAt); err != nil {
			continue
		}
		// Compatible with legacy RFC3339 data: normalized to SQLite time format on read.
		rec.CreatedAt = timeutil.Normalize(rec.CreatedAt)
		items = append(items, rec)
	}
	return items, nil
}
