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

// P2-4 持久化用量 outbox。
//
// 背景：社区 relay 原先在请求结束后异步上报平台，失败只记日志，进程重启或
// 平台短时不可用都会让平台账本少记。这里把待上报事件先落到本地 JSONL
// （整文件原子重写），再由后台 worker 指数退避重投；平台侧以 request_id 幂等，
// 重复投递不会重复计费。
const (
	outboxFlushInterval = 5 * time.Second
	outboxMaxAttempts   = 20
	outboxMaxBackoff    = 10 * time.Minute
)

// outboxRecord 是一条待上报的用量事件。
type outboxRecord struct {
	Key       string    `json:"key"`
	Event     Event     `json:"event"`
	Attempts  int       `json:"attempts"`
	NextAt    time.Time `json:"next_at"`
	CreatedAt time.Time `json:"created_at"`
}

// Outbox 是持久化上报队列；deliver 返回 true 表示平台已接收或明确拒绝（可移除）。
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

// InitOutbox 初始化全局 outbox 并启动后台重投；path 为空时退化为内存队列。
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

// GetOutbox 返回全局 outbox（未初始化时为 nil）。
func GetOutbox() *Outbox {
	return globalOutbox
}

// PendingUsageCount 返回待回传平台的事件条数，供运维面板采集。
func PendingUsageCount() int {
	if globalOutbox == nil {
		return 0
	}
	return globalOutbox.Pending()
}

// CloseOutbox 停止后台协程并落盘未投递记录，供优雅停机与测试收尾使用。
func CloseOutbox() {
	if globalOutbox != nil {
		globalOutbox.Stop()
		globalOutbox = nil
	}
}

// NewOutbox 构造一个 outbox。
func NewOutbox(path string, deliver func(Event) bool) *Outbox {
	return &Outbox{
		path:        path,
		deliver:     deliver,
		stop:        make(chan struct{}),
		wake:        make(chan struct{}, 1),
		maxAttempts: outboxMaxAttempts,
	}
}

// Start 启动后台重投协程。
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

// Stop 停止后台协程并落盘未投递记录。
func (o *Outbox) Stop() {
	if o == nil {
		return
	}
	o.stopOnce.Do(func() { close(o.stop) })
	o.mu.Lock()
	_ = o.flushLocked()
	o.mu.Unlock()
}

// Enqueue 把一条事件写入队列并立即落盘。必填字段不全或同一 request_id 已存在时忽略。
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

// Pending 返回待投递条数。
func (o *Outbox) Pending() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.records)
}

// DrainOnce 执行一轮投递；供测试与优雅停机调用。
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

// load 从磁盘恢复未投递记录。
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

// flushLocked 原子重写 outbox 文件（先写临时文件再 rename）。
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

// outboxBackoff 返回第 attempts 次失败后的退避时长（上限 10 分钟）。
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

// validEvent 校验上报必填字段，避免不可投递事件占满队列。
func validEvent(ev Event) bool {
	return ev.RequestID != "" && ev.UserID != "" && ev.ChannelID != "" && ev.Model != ""
}

// deliverEvent 把一条事件投递到平台并返回是否可移除：
// 2xx 成功；401/403/429/5xx 视为可重试；其它 4xx 视为永久拒绝直接丢弃。
func deliverEvent(ev Event) bool {
	token := internalToken()
	if token == "" {
		return false
	}
	return postEvent(ev, token)
}
