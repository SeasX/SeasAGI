package livetrace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// collector is a thread-safe sink.
type collector struct {
	mu    sync.Mutex
	snaps []Snapshot
}

func (c *collector) sink(s Snapshot) {
	c.mu.Lock()
	c.snaps = append(c.snaps, s)
	c.mu.Unlock()
}

func (c *collector) last(id string) (Snapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.snaps) - 1; i >= 0; i-- {
		if c.snaps[i].RequestID == id {
			return c.snaps[i], true
		}
	}
	return Snapshot{}, false
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestNilHubAndRequestAreSafe(t *testing.T) {
	var h *Hub
	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "x"})
	if r != nil || ctx == nil {
		t.Fatalf("nil hub should return nil request and the parent ctx")
	}
	rctx, round := r.StartRound(ctx, StepInfo{ChannelID: "c"})
	if rctx != ctx || round != 0 {
		t.Fatalf("nil request StartRound must be a no-op")
	}
	r.FinishRound(round, "success", "", 1)
	r.AddStep(StepInfo{}, "circuit_open", "", 0)
	r.Commit(1)
	r.AddOutput()
	r.SetRouting("m", "")
	r.Finish(Outcome{Status: StatusSuccess})
	if r.Interrupted(1) || r.ID() != "" {
		t.Fatal("nil request accessors must be zero")
	}
	if err := h.Interrupt("x", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nil hub interrupt: %v", err)
	}
	if got := h.List(); len(got) != 0 {
		t.Fatalf("nil hub list: %v", got)
	}
	h.SetSink(func(Snapshot) {})
	h.Close()
}

func TestLifecycleIsBroadcast(t *testing.T) {
	h := NewHub()
	defer h.Close()
	c := &collector{}
	h.SetSink(c.sink)

	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_1", LogicalModel: "gpt", SourceProtocol: "openai", Stream: true})
	if FromContext(ctx) != r || FromContext(context.Background()) != nil {
		t.Fatal("Begin must attach the request to its context")
	}
	waitFor(t, func() bool { s, ok := c.last("req_1"); return ok && s.Status == StatusRunning })

	rctx, round := r.StartRound(ctx, StepInfo{ChannelID: "ch-a", UpstreamModel: "m-a", TargetProtocol: "anthropic"})
	if round != 1 {
		t.Fatalf("round = %d", round)
	}
	waitFor(t, func() bool {
		s, _ := c.last("req_1")
		return s.Sending && len(s.RouteSteps) == 1 && s.RouteSteps[0].Status == StepRunning
	})
	r.FinishRound(round, "retryable_failure", "502 bad gateway", 12)
	if rctx.Err() == nil {
		t.Fatal("a failed round must release its context")
	}
	waitFor(t, func() bool {
		s, _ := c.last("req_1")
		return !s.Sending && s.Error == "502 bad gateway" && s.RouteSteps[0].Status == "retryable_failure"
	})

	rctx2, round2 := r.StartRound(ctx, StepInfo{ChannelID: "ch-b", UpstreamModel: "m-b"})
	r.FinishRound(round2, "success", "", 30)
	if rctx2.Err() != nil {
		t.Fatal("a successful round must keep its context alive for the body read")
	}
	r.Commit(42)
	for i := 0; i < 10; i++ {
		r.AddOutput()
	}
	r.Finish(Outcome{Status: StatusSuccess, HTTPStatus: 200, Usage: &Usage{InputTokens: 3, OutputTokens: 7}})
	if rctx2.Err() == nil || ctx.Err() == nil {
		t.Fatal("finish must release request and round contexts")
	}
	waitFor(t, func() bool { s, _ := c.last("req_1"); return s.Status == StatusSuccess })
	final, _ := c.last("req_1")
	if final.Round != 2 || len(final.RouteSteps) != 2 || final.TTFTMs != 42 || final.OutputChunks != 10 {
		t.Fatalf("unexpected final snapshot: %+v", final)
	}
	if final.Usage == nil || final.Usage.OutputTokens != 7 || final.ChannelID != "ch-b" {
		t.Fatalf("unexpected final usage/channel: %+v", final)
	}

	// Finish is idempotent.
	r.Finish(Outcome{Status: StatusFailure, Error: "late"})
	if s, _ := h.Get("req_1"); s.Status != StatusSuccess {
		t.Fatalf("second finish changed status to %s", s.Status)
	}
}

func TestInterruptMatchesRoundOnly(t *testing.T) {
	h := NewHub()
	defer h.Close()
	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_i"})

	rctx1, round1 := r.StartRound(ctx, StepInfo{ChannelID: "a"})
	if err := h.Interrupt("req_i", round1+1); !errors.Is(err, ErrRoundFinished) {
		t.Fatalf("wrong round should be rejected, got %v", err)
	}
	if rctx1.Err() != nil {
		t.Fatal("wrong-round interrupt must not cancel the current round")
	}
	if err := h.Interrupt("req_i", round1); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	if rctx1.Err() == nil || ctx.Err() != nil {
		t.Fatal("interrupt must cancel only the round context")
	}
	if !r.Interrupted(round1) {
		t.Fatal("round should be reported as interrupted")
	}
	r.FinishRound(round1, StepInterrupted, "interrupted by user", 5)

	// A stale click for round 1 must not kill round 2.
	rctx2, round2 := r.StartRound(ctx, StepInfo{ChannelID: "b"})
	if err := h.Interrupt("req_i", round1); !errors.Is(err, ErrRoundFinished) {
		t.Fatalf("stale interrupt should be rejected, got %v", err)
	}
	if rctx2.Err() != nil || r.Interrupted(round2) {
		t.Fatal("stale interrupt leaked into the next round")
	}
	r.FinishRound(round2, "success", "", 1)
	if err := h.Interrupt("req_i", round2); !errors.Is(err, ErrRoundFinished) {
		t.Fatalf("interrupting a finished round: %v", err)
	}
	r.Finish(Outcome{Status: StatusSuccess})
	if err := h.Interrupt("req_i", round2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("interrupting a finished request: %v", err)
	}
}

func TestCancelRequestMarksCanceled(t *testing.T) {
	h := NewHub()
	defer h.Close()
	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_c"})
	rctx, _ := r.StartRound(ctx, StepInfo{ChannelID: "a"})
	if err := h.CancelRequest("req_c"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if ctx.Err() == nil || rctx.Err() == nil {
		t.Fatal("cancel must propagate to request and round contexts")
	}
	r.Finish(Outcome{Status: StatusFailure, HTTPStatus: 499, Error: "request canceled by client"})
	s, _ := h.Get("req_c")
	if s.Status != StatusCanceled {
		t.Fatalf("status = %s", s.Status)
	}
	if s.RouteSteps[0].Status == StepRunning {
		t.Fatal("dangling running step after finish")
	}
	if err := h.CancelRequest("req_c"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel after finish: %v", err)
	}
	if err := h.CancelRequest("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel missing: %v", err)
	}
}

func TestOutputIsThrottled(t *testing.T) {
	h := NewHub()
	defer h.Close()
	var mu sync.Mutex
	clock := time.Unix(1000, 0)
	h.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	advance := func(d time.Duration) { mu.Lock(); clock = clock.Add(d); mu.Unlock() }

	r, _ := h.Begin(context.Background(), BeginInfo{RequestID: "req_t", Stream: true})
	r.Commit(10)
	s0, _ := h.Get("req_t")
	for i := 0; i < 100; i++ {
		r.AddOutput()
	}
	s1, _ := h.Get("req_t")
	if s1.Seq != s0.Seq {
		t.Fatalf("chunks within the throttle window must not publish (seq %d -> %d)", s0.Seq, s1.Seq)
	}
	advance(OutputPublishInterval)
	r.AddOutput()
	s2, _ := h.Get("req_t")
	if s2.Seq == s1.Seq || s2.OutputChunks != 101 {
		t.Fatalf("expected a throttled publish with 101 chunks, got seq %d chunks %d", s2.Seq, s2.OutputChunks)
	}
}

func TestFinishedRequestsArePruned(t *testing.T) {
	h := NewHub()
	defer h.Close()
	h.maxFinished = 3
	active, _ := h.Begin(context.Background(), BeginInfo{RequestID: "active"})
	for i := 0; i < 10; i++ {
		r, _ := h.Begin(context.Background(), BeginInfo{RequestID: fmt.Sprintf("done_%02d", i)})
		r.Finish(Outcome{Status: StatusSuccess})
	}
	list := h.List()
	if len(list) != 4 {
		t.Fatalf("expected 3 finished + 1 active, got %d", len(list))
	}
	if _, ok := h.Get("done_00"); ok {
		t.Fatal("oldest finished request should be pruned")
	}
	if _, ok := h.Get("active"); !ok {
		t.Fatal("active request must never be pruned")
	}
	active.Finish(Outcome{Status: StatusSuccess})
}

func TestSlowSinkNeverBlocksWriters(t *testing.T) {
	h := NewHub()
	defer h.Close()
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	h.SetSink(func(Snapshot) { <-release })

	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_s"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 1000; i++ {
			_, round := r.StartRound(ctx, StepInfo{ChannelID: "a"})
			r.FinishRound(round, "retryable_failure", "x", 1)
		}
		r.Finish(Outcome{Status: StatusFailure, Error: "all failed"})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("writers blocked on a stalled sink")
	}
}

func TestCoalescedDeliveryKeepsTerminalState(t *testing.T) {
	h := NewHub()
	defer h.Close()
	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release() // runs before Close even when the test fails, so teardown never deadlocks
	entered := make(chan struct{})
	c := &collector{}
	first := true
	h.SetSink(func(s Snapshot) {
		if first {
			first = false
			close(entered)
			<-gate
		}
		c.sink(s)
	})
	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_k"})
	select {
	case <-entered: // the dispatcher is now stuck delivering the first update
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher never delivered the first update")
	}
	for i := 0; i < 50; i++ {
		_, round := r.StartRound(ctx, StepInfo{ChannelID: "a"})
		r.FinishRound(round, "retryable_failure", "x", 1)
	}
	r.Finish(Outcome{Status: StatusFailure, Error: "boom"})
	release()
	waitFor(t, func() bool { s, ok := c.last("req_k"); return ok && s.Status == StatusFailure })
	c.mu.Lock()
	n := len(c.snaps)
	c.mu.Unlock()
	if n > 5 {
		t.Fatalf("updates were not coalesced: %d deliveries", n)
	}
}

func TestConcurrentRequestsRace(t *testing.T) {
	h := NewHub()
	defer h.Close()
	c := &collector{}
	h.SetSink(c.sink)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("req_%d", i)
			r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: id, Stream: true})
			for k := 0; k < 3; k++ {
				_, round := r.StartRound(ctx, StepInfo{ChannelID: "c"})
				if k%2 == 0 {
					_ = h.Interrupt(id, round)
				}
				r.FinishRound(round, "retryable_failure", "e", 1)
			}
			r.Commit(1)
			for k := 0; k < 20; k++ {
				r.AddOutput()
			}
			r.Finish(Outcome{Status: StatusSuccess})
		}(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 20; k++ {
				_ = h.List()
			}
		}()
	}
	wg.Wait()
	for _, s := range h.List() {
		if s.Status != StatusSuccess {
			t.Fatalf("%s ended %s", s.RequestID, s.Status)
		}
	}
}

func TestErrorTextIsTruncated(t *testing.T) {
	long := strings.Repeat("错", 400)
	got := truncate(long)
	if len(got) > maxErrorLen+len("…") {
		t.Fatalf("truncate kept %d bytes", len(got))
	}
	if !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "错") {
		t.Fatalf("unexpected truncation %q", got[:12])
	}
	for _, r := range strings.TrimSuffix(got, "…") {
		if r == '�' {
			t.Fatal("truncate split a UTF-8 sequence")
		}
	}
}

func TestLateSinkReceivesCurrentState(t *testing.T) {
	h := NewHub()
	defer h.Close()
	r, _ := h.Begin(context.Background(), BeginInfo{RequestID: "req_late"})
	c := &collector{}
	h.SetSink(c.sink)
	waitFor(t, func() bool { _, ok := c.last("req_late"); return ok })
	r.Finish(Outcome{Status: StatusSuccess})
}

// Canceling after the response was committed (mid-stream) must not be reported as a success.
func TestCancelAfterCommitEndsCanceledEvenOnSuccessOutcome(t *testing.T) {
	h := NewHub()
	defer h.Close()
	r, ctx := h.Begin(context.Background(), BeginInfo{RequestID: "req_mid", Stream: true})
	_, round := r.StartRound(ctx, StepInfo{ChannelID: "a"})
	r.FinishRound(round, "success", "", 5)
	r.Commit(5)
	if r.CanceledByUser() {
		t.Fatal("not canceled yet")
	}
	if err := h.CancelRequest("req_mid"); err != nil {
		t.Fatalf("cancel while committed: %v", err)
	}
	if !r.CanceledByUser() || ctx.Err() == nil {
		t.Fatal("cancel must be recorded and propagate to the request context")
	}
	r.Finish(Outcome{Status: StatusSuccess, HTTPStatus: 200})
	s, _ := h.Get("req_mid")
	if s.Status != StatusCanceled || s.Error == "" {
		t.Fatalf("expected canceled with a reason, got %s %q", s.Status, s.Error)
	}
}
