package usage

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
)

// P2-4 persistent usage outbox.
//
// Background: the community relay used to report to the platform asynchronously after each request and only logged failures, so a process
// restart or a brief platform outage made the platform ledger under-count. Pending events are now persisted locally as JSONL first
// (whole-file atomic rewrite), then re-delivered by a background worker with exponential backoff; the platform deduplicates by request_id,
// so repeated delivery is never billed twice.
const (
	outboxFlushInterval = 5 * time.Second
	outboxMaxAttempts   = 20
	outboxMaxBackoff    = 10 * time.Minute
)

// outboxRecord is a single pending usage event.
type outboxRecord struct {
	Key       string    `json:"key"`
	Event     Event     `json:"event"`
	Attempts  int       `json:"attempts"`
	NextAt    time.Time `json:"next_at"`
	CreatedAt time.Time `json:"created_at"`
}

// Outbox is a persistent report queue; deliver returns true when the platform accepted or explicitly rejected the event (it can then be removed).
type Outbox struct {
	mu          sync.Mutex
	path        string
	records     []outboxRecord
	deliver     func(Event) bool
	stop        chan struct{}
	wake        chan struct{}
	stopOnce    sync.Once
	started     bool
	maxAttempts int
}

var globalOutbox *Outbox

// InitOutbox initializes the global outbox and starts background re-delivery; an empty path degrades to an in-memory queue.
func InitOutbox(path string) {
	globalOutbox = NewOutbox(path, deliverEvent)
	if path != "" {
		if err := globalOutbox.load(); err != nil {
			logging.Warningf("usage outbox: load %s failed: %v", path, err)
		}
	}
	globalOutbox.Start()
	if pending := globalOutbox.Pending(); pending > 0 {
		logging.Infof("usage outbox: recovered %d pending events", pending)
	}
}

// GetOutbox returns the global outbox (nil when not initialized).
func GetOutbox() *Outbox {
	return globalOutbox
}

// PendingUsageCount returns the number of events waiting to be reported to the platform, for ops dashboards.
func PendingUsageCount() int {
	if globalOutbox == nil {
		return 0
	}
	return globalOutbox.Pending()
}

// CloseOutbox stops the background goroutine and flushes undelivered records, for graceful shutdown and test teardown.
func CloseOutbox() {
	if globalOutbox != nil {
		globalOutbox.Stop()
		globalOutbox = nil
	}
}

// NewOutbox constructs an outbox.
func NewOutbox(path string, deliver func(Event) bool) *Outbox {
	return &Outbox{
		path:        path,
		deliver:     deliver,
		stop:        make(chan struct{}),
		wake:        make(chan struct{}, 1),
		maxAttempts: outboxMaxAttempts,
	}
}

// Start launches the background re-delivery goroutine.
func (o *Outbox) Start() {
	if o == nil || o.deliver == nil {
		return
	}
	o.mu.Lock()
	if o.started {
		o.mu.Unlock()
		return
	}
	o.started = true
	o.mu.Unlock()
	go o.loop()
}

// Stop stops the background goroutine and flushes undelivered records.
func (o *Outbox) Stop() {
	if o == nil {
		return
	}
	o.stopOnce.Do(func() { close(o.stop) })
	o.mu.Lock()
	_ = o.flushLocked()
	o.mu.Unlock()
}

// Enqueue writes an event to the queue and flushes immediately. Events with missing required fields or a duplicate request_id are ignored.
func (o *Outbox) Enqueue(ev Event) {
	if o == nil || !validEvent(ev) {
		return
	}
	now := time.Now().UTC()
	key := ev.RequestID
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, rec := range o.records {
		if rec.Key == key {
			return
		}
	}
	o.records = append(o.records, outboxRecord{
		Key:       key,
		Event:     ev,
		NextAt:    now,
		CreatedAt: now,
	})
	_ = o.flushLocked()
	o.wakeWorker()
}

// Pending returns the number of undelivered entries.
func (o *Outbox) Pending() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.records)
}

// DrainOnce runs one delivery round; used by tests and graceful shutdown.
func (o *Outbox) DrainOnce(now time.Time) int {
	if o == nil || o.deliver == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	delivered := 0
	kept := o.records[:0]
	for _, rec := range o.records {
		if rec.NextAt.After(now) {
			kept = append(kept, rec)
			continue
		}
		if o.deliver(rec.Event) {
			delivered++
			continue
		}
		rec.Attempts++
		if rec.Attempts >= o.maxAttempts {
			logging.Warningf("usage outbox: dropping event %s after %d attempts", rec.Key, rec.Attempts)
			continue
		}
		rec.NextAt = now.Add(outboxBackoff(rec.Attempts))
		kept = append(kept, rec)
	}
	o.records = kept
	_ = o.flushLocked()
	return delivered
}

func (o *Outbox) loop() {
	ticker := time.NewTicker(outboxFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-o.stop:
			return
		case <-ticker.C:
			o.DrainOnce(time.Now().UTC())
		case <-o.wake:
			o.DrainOnce(time.Now().UTC())
		}
	}
}

func (o *Outbox) wakeWorker() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// load restores undelivered records from disk.
func (o *Outbox) load() error {
	if o.path == "" {
		return nil
	}
	f, err := os.Open(o.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	records := make([]outboxRecord, 0)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec outboxRecord
		if err := json.Unmarshal(line, &rec); err != nil || rec.Key == "" || !validEvent(rec.Event) {
			logging.Warningf("usage outbox: skip malformed record")
			continue
		}
		records = append(records, rec)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	o.mu.Lock()
	o.records = records
	o.mu.Unlock()
	return nil
}

// flushLocked atomically rewrites the outbox file (write a temp file, then rename).
func (o *Outbox) flushLocked() error {
	if o.path == "" {
		return nil
	}
	dir := filepath.Dir(o.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".usage-outbox-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	w := bufio.NewWriter(tmp)
	for _, rec := range o.records {
		raw, err := json.Marshal(rec)
		if err != nil {
			continue
		}
		if _, err := w.Write(append(raw, '\n')); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, o.path)
}

// outboxBackoff returns the backoff after the attempts-th failure (capped at 10 minutes).
func outboxBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 6 {
		attempts = 6
	}
	d := time.Duration(1<<attempts) * 10 * time.Second
	if d > outboxMaxBackoff {
		d = outboxMaxBackoff
	}
	return d
}

// validEvent checks the required reporting fields so undeliverable events cannot clog the queue.
func validEvent(ev Event) bool {
	return ev.RequestID != "" && ev.UserID != "" && ev.ChannelID != "" && ev.Model != ""
}

// deliverEvent delivers one event to the platform and reports whether it can be removed:
// 2xx success; 401/403/429/5xx are retryable; any other 4xx is a permanent rejection and is dropped.
func deliverEvent(ev Event) bool {
	token := internalToken()
	if token == "" {
		return false
	}
	return postEvent(ev, token)
}
