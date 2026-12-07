package mitm

import (
	"io"
	"strings"
	"testing"
	"time"
)

// TestStringReaderAndBufReader covers stringReader and newBufReader.
func TestStringReaderAndBufReader(t *testing.T) {
	data, err := io.ReadAll(stringReader("hello-world"))
	if err != nil {
		t.Fatalf("读取 stringReader: %v", err)
	}
	if string(data) != "hello-world" {
		t.Fatalf("stringReader 内容 = %q, want hello-world", string(data))
	}

	br := newBufReader(strings.NewReader("line1\nline2\n"))
	line, err := br.ReadString('\n')
	if err != nil || line != "line1\n" {
		t.Fatalf("newBufReader 读取 = (%q, %v), want (\"line1\\n\", nil)", line, err)
	}
}

// TestNewHealthProbeDefaultInterval covers falling back to the default when interval<=0.
func TestNewHealthProbeDefaultInterval(t *testing.T) {
	if p := NewHealthProbe(nil, 0, nil); p.interval != 10*time.Second {
		t.Errorf("interval 为 0 时应回退 10s，实际 %v", p.interval)
	}
	if p := NewHealthProbe(nil, -1*time.Second, nil); p.interval != 10*time.Second {
		t.Errorf("interval 为负时应回退 10s，实际 %v", p.interval)
	}
}

// TestNewInterceptLoggerDefaultCapacity covers falling back to the default capacity when capacity<1.
func TestNewInterceptLoggerDefaultCapacity(t *testing.T) {
	if l := NewInterceptLogger(0).(*ringBufferLogger); l.cap != 200 {
		t.Errorf("capacity 为 0 时应回退 200，实际 %d", l.cap)
	}
	if l := NewInterceptLogger(-3).(*ringBufferLogger); l.cap != 200 {
		t.Errorf("capacity 为负时应回退 200，实际 %d", l.cap)
	}
}
