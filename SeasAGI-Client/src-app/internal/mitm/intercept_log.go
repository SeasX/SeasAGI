package mitm

import "sync"

// ringBufferLogger is a ring-buffer intercept log that is thread-safe with a fixed capacity.
type ringBufferLogger struct {
	buf   []InterceptEntry
	head  int // next write position
	count int // number of written entries (equals the actual length before exceeding cap)
	mu    sync.Mutex
	cap   int
}

// NewInterceptLogger creates a ring-buffer logger instance. capacity is the maximum number of entries retained.
func NewInterceptLogger(capacity int) InterceptLogger {
	if capacity < 1 {
		capacity = 200
	}
	return &ringBufferLogger{
		buf: make([]InterceptEntry, capacity),
		cap: capacity,
	}
}

// Log appends an intercept record.
func (r *ringBufferLogger) Log(entry InterceptEntry) {
	r.mu.Lock()
	r.buf[r.head] = entry
	r.head = (r.head + 1) % r.cap
	if r.count < r.cap {
		r.count++
	}
	r.mu.Unlock()
}

// Recent returns the most recent n records (in chronological order).
func (r *ringBufferLogger) Recent(n int) []InterceptEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	if n <= 0 {
		return []InterceptEntry{}
	}
	if n > r.count {
		n = r.count
	}

	result := make([]InterceptEntry, 0, n)
	// Compute the start position: the position of the oldest record
	start := (r.head - r.count + r.cap) % r.cap
	for i := r.count - n; i < r.count; i++ {
		idx := (start + i) % r.cap
		result = append(result, r.buf[idx])
	}
	return result
}
