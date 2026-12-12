// Package livetrace keeps an in-process view of gateway requests while they run, so the desktop
// log page can show every routing hop as it happens instead of waiting for the persisted log.
//
// Design (adapted from a reference relay's request-state tracker):
//   - One Hub per gateway owns every live request; all state sits behind a single mutex and is only
//     ever copied out (Snapshot), never shared.
//   - Every state change marks the request dirty and wakes a dispatcher goroutine with a
//     non-blocking send. The dispatcher coalesces dirty requests (latest snapshot wins) and calls the
//     sink outside the lock, so a slow or absent subscriber can never block the forwarding path, and
//     terminal states are never dropped.
//   - Snapshots carry routing metadata only: request/response bodies never enter the hub.
//   - Each request keeps a requestCancel (abort the whole request) and the round currently waiting on
//     an upstream keeps a roundCancel, matched by round number so a late click cannot kill the next
//     attempt.
package livetrace

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Status is the lifecycle state of a traced request.
type Status string

const (
	StatusRunning   Status = "running"   // selecting a channel, waiting on or retrying an upstream
	StatusCommitted Status = "committed" // the first byte reached the client; no further failover
	StatusSuccess   Status = "success"   // the response was fully delivered
	StatusFailure   Status = "failure"   // the request ended with an error
	StatusCanceled  Status = "canceled"  // the client went away or the user canceled it
)

// Step statuses written by the hub itself; the gateway also records its own attempt statuses
// (success, retryable_failure, circuit_open, hold_wait, ...).
const (
	StepRunning     = "running"
	StepInterrupted = "interrupted"
)

const (
	// DefaultMaxFinished is how many finished requests stay visible next to the active ones.
	DefaultMaxFinished = 50
	// OutputPublishInterval throttles streaming progress updates.
	OutputPublishInterval = 500 * time.Millisecond
	// maxErrorLen caps error text carried by high-frequency snapshots.
	maxErrorLen = 512
)

var (
	ErrNotFound      = errors.New("request is not active")
	ErrRoundFinished = errors.New("round already finished")
)

// Step is one routing hop as it happens.
type Step struct {
	Round          int    `json:"round"`
	ChannelID      string `json:"channel_id"`
	UpstreamModel  string `json:"upstream_model"`
	TargetProtocol string `json:"target_protocol,omitempty"`
	StepRole       string `json:"step_role,omitempty"`
	WithinStep     bool   `json:"within_step,omitempty"`
	Status         string `json:"status"`
	Error          string `json:"error,omitempty"`
	StartedAt      string `json:"started_at"`
	LatencyMs      int64  `json:"latency_ms"`
}

// Usage is the token usage known when the request finishes.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// Snapshot is both the stored request state and the shape pushed to subscribers.
type Snapshot struct {
	RequestID      string `json:"request_id"`
	Seq            uint64 `json:"seq"` // increases with every change; lets subscribers drop stale updates
	Status         Status `json:"status"`
	StartedAt      string `json:"started_at"`
	UpdatedAt      string `json:"updated_at"`
	LogicalModel   string `json:"logical_model"`
	RequestedModel string `json:"requested_model,omitempty"`
	SourceProtocol string `json:"source_protocol"`
	TargetProtocol string `json:"target_protocol,omitempty"`
	MITMTarget     string `json:"mitm_target,omitempty"`
	Stream         bool   `json:"stream"`
	Round          int    `json:"round"`
	Sending        bool   `json:"sending"` // the latest round is still waiting on its upstream
	ChannelID      string `json:"channel_id,omitempty"`
	UpstreamModel  string `json:"upstream_model,omitempty"`
	RouteSteps     []Step `json:"route_steps"`
	TTFTMs         int64  `json:"ttft_ms"`
	DurationMs     int64  `json:"duration_ms"`
	OutputChunks   int64  `json:"output_chunks"`
	HTTPStatus     int    `json:"http_status,omitempty"`
	Usage          *Usage `json:"usage,omitempty"`
	Error          string `json:"error,omitempty"`
}

// BeginInfo describes a request entering the gateway.
type BeginInfo struct {
	RequestID      string
	LogicalModel   string
	RequestedModel string
	SourceProtocol string
	Stream         bool
}

// StepInfo identifies the channel a round is about to try.
type StepInfo struct {
	ChannelID      string
	UpstreamModel  string
	TargetProtocol string
	StepRole       string
	WithinStep     bool
}

// Outcome is the final verdict recorded when a request ends.
type Outcome struct {
	Status        Status
	HTTPStatus    int
	Error         string
	ChannelID     string
	UpstreamModel string
	Usage         *Usage
	// RouteSteps fills the trace when no hop was observed live (fusion, cache hits).
	RouteSteps []Step
}

// Hub tracks live requests and broadcasts their changes.
type Hub struct {
	mu          sync.Mutex
	requests    map[string]*Request
	finished    []string // finished request ids, oldest first
	maxFinished int
	seq         uint64

	sink     func(Snapshot)
	dirty    map[string]struct{}
	wake     chan struct{}
	stop     chan struct{}
	stopped  chan struct{}
	started  bool
	closed   bool
	now      func() time.Time
	throttle time.Duration
}

// NewHub returns an empty hub. Broadcasting starts once a sink is installed.
func NewHub() *Hub {
	return &Hub{
		requests:    make(map[string]*Request),
		maxFinished: DefaultMaxFinished,
		dirty:       make(map[string]struct{}),
		wake:        make(chan struct{}, 1),
		stop:        make(chan struct{}),
		stopped:     make(chan struct{}),
		now:         time.Now,
		throttle:    OutputPublishInterval,
	}
}

// SetSink installs the subscriber and starts the dispatcher. The sink runs on the dispatcher
// goroutine, outside the hub lock; it must not call back into the hub synchronously in a way that
// waits on the dispatcher. A nil sink stops delivery (updates are discarded).
func (h *Hub) SetSink(sink func(Snapshot)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.sink = sink
	if sink == nil {
		h.dirty = make(map[string]struct{})
		return
	}
	if !h.started {
		h.started = true
		go h.dispatch()
	}
	// Push the current state so a late subscriber starts consistent.
	for id := range h.requests {
		h.dirty[id] = struct{}{}
	}
	h.signalLocked()
}

// Close stops the dispatcher. Pending updates are discarded.
func (h *Hub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	started := h.started
	h.sink = nil
	h.mu.Unlock()
	close(h.stop)
	if started {
		<-h.stopped
	}
}

type requestCtxKey struct{}

// FromContext returns the traced request carried by ctx, or nil (tracking disabled).
func FromContext(ctx context.Context) *Request {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(requestCtxKey{}).(*Request)
	return r
}

// Begin registers a request in the running state. The returned context is a child of parent that
// CancelRequest cancels and that carries the request (see FromContext); the gateway must use it for
// all upstream work of this request.
func (h *Hub) Begin(parent context.Context, info BeginInfo) (*Request, context.Context) {
	if h == nil {
		return nil, parent
	}
	ctx, cancel := context.WithCancel(parent)
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	r := &Request{
		hub:           h,
		requestCancel: cancel,
		startedAt:     now,
		snap: Snapshot{
			RequestID:      info.RequestID,
			Status:         StatusRunning,
			StartedAt:      formatTime(now),
			LogicalModel:   info.LogicalModel,
			RequestedModel: info.RequestedModel,
			SourceProtocol: info.SourceProtocol,
			Stream:         info.Stream,
			RouteSteps:     []Step{},
		},
	}
	if old, exists := h.requests[r.snap.RequestID]; exists && old.active() {
		// Request ids are unique per process; a clash would orphan the old entry's cancel.
		old.requestCancel()
	}
	h.requests[r.snap.RequestID] = r
	h.publishLocked(r)
	return r, context.WithValue(ctx, requestCtxKey{}, r)
}

// List returns active requests and recently finished ones, newest first.
func (h *Hub) List() []Snapshot {
	if h == nil {
		return []Snapshot{}
	}
	h.mu.Lock()
	out := make([]Snapshot, 0, len(h.requests))
	for _, r := range h.requests {
		out = append(out, r.copyLocked())
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt > out[j].StartedAt
		}
		return out[i].RequestID > out[j].RequestID
	})
	return out
}

// Get returns one request's snapshot.
func (h *Hub) Get(requestID string) (Snapshot, bool) {
	if h == nil {
		return Snapshot{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.requests[requestID]
	if !ok {
		return Snapshot{}, false
	}
	return r.copyLocked(), true
}

// Interrupt aborts the upstream attempt of the given round, so the gateway fails over to the next
// candidate. It does nothing to later rounds.
func (h *Hub) Interrupt(requestID string, round int) error {
	if h == nil {
		return ErrNotFound
	}
	h.mu.Lock()
	r, ok := h.requests[requestID]
	if !ok || !r.active() {
		h.mu.Unlock()
		return ErrNotFound
	}
	if r.snap.Round != round || r.roundCancel == nil {
		h.mu.Unlock()
		return ErrRoundFinished
	}
	cancel := r.roundCancel
	r.roundCancel = nil
	r.interruptedRound = round
	h.mu.Unlock()
	cancel()
	return nil
}

// CancelRequest aborts the whole request: waiting, the current round and any later retries.
func (h *Hub) CancelRequest(requestID string) error {
	if h == nil {
		return ErrNotFound
	}
	h.mu.Lock()
	r, ok := h.requests[requestID]
	if !ok || !r.active() {
		h.mu.Unlock()
		return ErrNotFound
	}
	r.userCanceled = true
	cancel := r.requestCancel
	h.mu.Unlock()
	cancel()
	return nil
}

// publishLocked records a new version of r and schedules its broadcast; the caller holds h.mu.
func (h *Hub) publishLocked(r *Request) {
	h.seq++
	r.snap.Seq = h.seq
	r.snap.UpdatedAt = formatTime(h.now())
	if !r.active() {
		r.snap.DurationMs = r.finishedAt.Sub(r.startedAt).Milliseconds()
	} else {
		r.snap.DurationMs = h.now().Sub(r.startedAt).Milliseconds()
	}
	if h.sink == nil {
		return
	}
	h.dirty[r.snap.RequestID] = struct{}{}
	h.signalLocked()
}

func (h *Hub) signalLocked() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// dispatch delivers coalesced snapshots to the sink until Close.
func (h *Hub) dispatch() {
	defer close(h.stopped)
	for {
		select {
		case <-h.stop:
			return
		case <-h.wake:
		}
		h.mu.Lock()
		sink := h.sink
		batch := make([]Snapshot, 0, len(h.dirty))
		for id := range h.dirty {
			if r, ok := h.requests[id]; ok {
				batch = append(batch, r.copyLocked())
			}
		}
		h.dirty = make(map[string]struct{})
		h.mu.Unlock()
		if sink == nil {
			continue
		}
		sort.Slice(batch, func(i, j int) bool { return batch[i].Seq < batch[j].Seq })
		for _, snap := range batch {
			select {
			case <-h.stop:
				return
			default:
			}
			sink(snap)
		}
	}
}

// pruneLocked keeps at most maxFinished finished requests; the caller holds h.mu.
func (h *Hub) pruneLocked() {
	for len(h.finished) > h.maxFinished {
		id := h.finished[0]
		h.finished = h.finished[1:]
		if r, ok := h.requests[id]; ok && !r.active() {
			delete(h.requests, id)
			delete(h.dirty, id)
		}
	}
}

// Request is the per-request handle used by the gateway. Every method is safe on a nil receiver
// (tracking disabled) and safe for concurrent use.
type Request struct {
	hub              *Hub
	snap             Snapshot
	startedAt        time.Time
	finishedAt       time.Time
	requestCancel    context.CancelFunc
	roundCancel      context.CancelFunc
	interruptedRound int
	userCanceled     bool
	roundStarted     time.Time
	lastPublish      time.Time
}

func (r *Request) active() bool {
	return r.snap.Status == StatusRunning || r.snap.Status == StatusCommitted
}

func (r *Request) copyLocked() Snapshot {
	out := r.snap
	out.RouteSteps = append([]Step(nil), r.snap.RouteSteps...)
	if out.RouteSteps == nil {
		out.RouteSteps = []Step{}
	}
	if r.snap.Usage != nil {
		u := *r.snap.Usage
		out.Usage = &u
	}
	return out
}

// ID returns the request id ("" when tracking is disabled).
func (r *Request) ID() string {
	if r == nil {
		return ""
	}
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	return r.snap.RequestID
}

// SetRouting records the resolved logical model and the MITM source once they are known.
func (r *Request) SetRouting(logicalModel, mitmTarget string) {
	if r == nil {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !r.active() {
		return
	}
	if logicalModel != "" {
		r.snap.LogicalModel = logicalModel
	}
	r.snap.MITMTarget = mitmTarget
	h.publishLocked(r)
}

// StartRound records an upstream attempt and returns the context the attempt must use plus its
// round number. Interrupt(requestID, round) cancels only that context.
func (r *Request) StartRound(parent context.Context, info StepInfo) (context.Context, int) {
	if r == nil {
		return parent, 0
	}
	ctx, cancel := context.WithCancel(parent)
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !r.active() {
		// Finished concurrently (cannot happen on the normal path); keep the attempt cancellable.
		cancel()
		return ctx, 0
	}
	// A previous unfinished round is not canceled here: it may still be in use, and its context is
	// a child of the request context, which Finish releases. Interrupt only targets the latest round.
	now := h.now()
	r.snap.Round++
	r.roundStarted = now
	r.roundCancel = cancel
	r.snap.Sending = true
	r.snap.ChannelID = info.ChannelID
	r.snap.UpstreamModel = info.UpstreamModel
	if info.TargetProtocol != "" {
		r.snap.TargetProtocol = info.TargetProtocol
	}
	r.snap.OutputChunks = 0
	r.snap.Error = ""
	r.snap.RouteSteps = append(r.snap.RouteSteps, Step{
		Round:          r.snap.Round,
		ChannelID:      info.ChannelID,
		UpstreamModel:  info.UpstreamModel,
		TargetProtocol: info.TargetProtocol,
		StepRole:       info.StepRole,
		WithinStep:     info.WithinStep,
		Status:         StepRunning,
		StartedAt:      formatTime(now),
	})
	h.publishLocked(r)
	return ctx, r.snap.Round
}

// CanceledByUser reports whether CancelRequest was called while the request was active.
func (r *Request) CanceledByUser() bool {
	if r == nil {
		return false
	}
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	return r.userCanceled
}

// Interrupted reports whether the given round was aborted through Interrupt.
func (r *Request) Interrupted(round int) bool {
	if r == nil || round == 0 {
		return false
	}
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	return r.interruptedRound == round
}

// FinishRound records the result of a round. status "success" keeps the round context alive (the
// response body is still being read under it); any other status releases it.
func (r *Request) FinishRound(round int, status, errText string, latencyMs int64) {
	if r == nil || round == 0 {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.snap.Round == round {
		if r.roundCancel != nil {
			if status != "success" {
				r.roundCancel()
			}
			r.roundCancel = nil
		}
		r.snap.Sending = false
		r.snap.Error = truncate(errText)
	}
	for i := len(r.snap.RouteSteps) - 1; i >= 0; i-- {
		if r.snap.RouteSteps[i].Round == round {
			r.snap.RouteSteps[i].Status = status
			r.snap.RouteSteps[i].Error = truncate(errText)
			r.snap.RouteSteps[i].LatencyMs = latencyMs
			break
		}
	}
	h.publishLocked(r)
}

// AddStep records a hop that never reached an upstream (circuit open, cooldown, hold wait, ...).
func (r *Request) AddStep(info StepInfo, status, errText string, latencyMs int64) {
	if r == nil {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !r.active() {
		return
	}
	r.snap.RouteSteps = append(r.snap.RouteSteps, Step{
		Round:          0,
		ChannelID:      info.ChannelID,
		UpstreamModel:  info.UpstreamModel,
		TargetProtocol: info.TargetProtocol,
		StepRole:       info.StepRole,
		WithinStep:     info.WithinStep,
		Status:         status,
		Error:          truncate(errText),
		StartedAt:      formatTime(h.now().Add(-time.Duration(latencyMs) * time.Millisecond)),
		LatencyMs:      latencyMs,
	})
	h.publishLocked(r)
}

// Commit marks the first byte as delivered to the client.
func (r *Request) Commit(ttftMs int64) {
	if r == nil {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.snap.Status != StatusRunning {
		return
	}
	r.snap.Status = StatusCommitted
	r.snap.TTFTMs = ttftMs
	r.snap.Sending = false
	r.lastPublish = h.now()
	h.publishLocked(r)
}

// AddOutput counts one streamed chunk; snapshots are published at most every
// OutputPublishInterval.
func (r *Request) AddOutput() {
	if r == nil {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !r.active() {
		return
	}
	r.snap.OutputChunks++
	if now := h.now(); now.Sub(r.lastPublish) >= h.throttle {
		r.lastPublish = now
		h.publishLocked(r)
	}
}

// Finish finalizes the request and releases its contexts. Only the first call has an effect.
// A request the user canceled through CancelRequest always ends as canceled, even when the gateway
// had already committed the response (the stream was cut short, so it is not a success).
func (r *Request) Finish(out Outcome) {
	if r == nil {
		return
	}
	h := r.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if !r.active() {
		return
	}
	status := out.Status
	if status == "" {
		status = StatusFailure
	}
	if r.userCanceled {
		status = StatusCanceled
		if out.Error == "" {
			out.Error = "canceled by user"
		}
	}
	r.snap.Status = status
	r.snap.HTTPStatus = out.HTTPStatus
	r.snap.Sending = false
	if status == StatusSuccess {
		r.snap.Error = ""
	} else if out.Error != "" {
		r.snap.Error = truncate(out.Error)
	}
	if out.ChannelID != "" {
		r.snap.ChannelID = out.ChannelID
	}
	if out.UpstreamModel != "" {
		r.snap.UpstreamModel = out.UpstreamModel
	}
	if out.Usage != nil {
		u := *out.Usage
		r.snap.Usage = &u
	}
	if len(r.snap.RouteSteps) == 0 && len(out.RouteSteps) > 0 {
		r.snap.RouteSteps = append([]Step(nil), out.RouteSteps...)
	}
	// Close any hop still marked running so the final trace is never left dangling.
	for i := range r.snap.RouteSteps {
		if r.snap.RouteSteps[i].Status == StepRunning {
			r.snap.RouteSteps[i].Status = string(status)
		}
	}
	r.finishedAt = h.now()
	if r.roundCancel != nil {
		r.roundCancel()
		r.roundCancel = nil
	}
	r.requestCancel()
	h.publishLocked(r)
	h.finished = append(h.finished, r.snap.RequestID)
	h.pruneLocked()
}

func truncate(s string) string {
	if len(s) <= maxErrorLen {
		return s
	}
	cut := maxErrorLen
	// Avoid splitting a UTF-8 sequence.
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
