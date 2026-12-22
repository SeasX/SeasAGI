package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// traceSink collects broadcast snapshots.
type traceSink struct {
	mu    sync.Mutex
	snaps []livetrace.Snapshot
}

func (s *traceSink) add(snap livetrace.Snapshot) {
	s.mu.Lock()
	s.snaps = append(s.snaps, snap)
	s.mu.Unlock()
}

func (s *traceSink) all() []livetrace.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]livetrace.Snapshot(nil), s.snaps...)
}

func waitTrace(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// activeTrace returns the single request currently tracked.
func onlyTrace(t *testing.T, svc *Service) livetrace.Snapshot {
	t.Helper()
	list := svc.LiveTraces().List()
	if len(list) != 1 {
		t.Fatalf("expected exactly one traced request, got %d", len(list))
	}
	return list[0]
}

// hangingUpstream blocks every request until the caller goes away.
func hangingUpstream(t *testing.T) *scriptedUpstream {
	return newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = io.ReadAll(r.Body)
		<-r.Context().Done()
	})
}

func TestLiveTraceRecordsFailoverHopsAndSharesLogID(t *testing.T) {
	failing := newScriptedUpstream(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		replyStatus(w, http.StatusBadGateway, `{"error":{"message":"bad gateway"}}`)
	})
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_fail", url: failing.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)

	rec := postChat(t, svc, resilienceChatBody(false))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	snap := onlyTrace(t, svc)
	if snap.Status != livetrace.StatusSuccess || snap.Round != 2 || snap.ChannelID != "ch_backup" {
		t.Fatalf("unexpected final trace: %+v", snap)
	}
	if len(snap.RouteSteps) != 2 || snap.RouteSteps[0].Status != "retryable_failure" || snap.RouteSteps[1].Status != "success" {
		t.Fatalf("unexpected hops: %+v", snap.RouteSteps)
	}
	if snap.LogicalModel != resilienceCombo || snap.SourceProtocol == "" || snap.HTTPStatus != http.StatusOK {
		t.Fatalf("missing routing metadata: %+v", snap)
	}
	logged, err := svc.logSvc.ListLogs(10, 0)
	if err != nil || len(logged) != 1 {
		t.Fatalf("persisted logs: %v (%d)", err, len(logged))
	}
	if logged[0].RequestID != snap.RequestID {
		t.Fatalf("live trace %s and persisted log %s must share the request id", snap.RequestID, logged[0].RequestID)
	}
	if logged[0].Hash == "" || len(logged[0].RouteSteps) != 2 {
		t.Fatalf("persisted log lost its hash chain or steps: %+v", logged[0])
	}
}

func TestInterruptActiveRoundFailsOverToNextChannel(t *testing.T) {
	for _, stream := range []bool{false, true} {
		stream := stream
		t.Run(map[bool]string{false: "json", true: "stream"}[stream], func(t *testing.T) {
			stuck := hangingUpstream(t)
			backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
			svc := newResilienceGateway(t, []testChannel{{id: "ch_stuck", url: stuck.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)
			// A breaker that trips on the first counted failure proves the interrupt is never blamed on the channel.
			breaker := providers.NewCircuitBreaker(1, time.Minute)
			svc.cbMu.Lock()
			svc.circuitBreakers["ch_stuck"] = breaker
			svc.cbMu.Unlock()

			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- postChat(t, svc, resilienceChatBody(stream)) }()

			var snap livetrace.Snapshot
			waitTrace(t, "round 1 to be sending", func() bool {
				list := svc.LiveTraces().List()
				if len(list) != 1 {
					return false
				}
				snap = list[0]
				return snap.Sending && snap.Round == 1 && snap.ChannelID == "ch_stuck"
			})
			// A stale round number must be rejected and leave the attempt alone.
			if err := svc.LiveTraces().Interrupt(snap.RequestID, 2); err == nil {
				t.Fatal("interrupting a round that has not started must fail")
			}
			if err := svc.LiveTraces().Interrupt(snap.RequestID, 1); err != nil {
				t.Fatalf("interrupt: %v", err)
			}

			var rec *httptest.ResponseRecorder
			select {
			case rec = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("request still stuck after interrupting the round")
			}
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from-backup") {
				t.Fatalf("interrupt must fail over, got %d: %s", rec.Code, rec.Body.String())
			}
			final := onlyTrace(t, svc)
			if final.Status != livetrace.StatusSuccess || len(final.RouteSteps) != 2 ||
				final.RouteSteps[0].Status != livetrace.StepInterrupted || final.RouteSteps[1].Status != "success" {
				t.Fatalf("unexpected trace %+v", final.RouteSteps)
			}
			if final.Stream != stream || (stream && final.OutputChunks == 0) {
				t.Fatalf("streaming progress missing: %+v", final)
			}
			// An interrupt is the user's call, not a channel failure.
			if state := breaker.State(); state != "closed" {
				t.Fatalf("interrupt must not trip the breaker, state=%s", state)
			}
		})
	}
}

func TestCancelActiveRequestEndsRequestAsCanceled(t *testing.T) {
	stuck := hangingUpstream(t)
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "from-backup") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch_stuck", url: stuck.srv.URL}, {id: "ch_backup", url: backup.srv.URL}}, nil)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postChat(t, svc, resilienceChatBody(true)) }()
	var snap livetrace.Snapshot
	waitTrace(t, "request to be sending", func() bool {
		list := svc.LiveTraces().List()
		if len(list) != 1 {
			return false
		}
		snap = list[0]
		return snap.Sending
	})
	if err := svc.LiveTraces().CancelRequest(snap.RequestID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request still running after cancel")
	}
	if rec.Code != 499 {
		t.Fatalf("expected 499 after cancel, got %d: %s", rec.Code, rec.Body.String())
	}
	if backup.hits.Load() != 0 {
		t.Fatal("a canceled request must not fail over")
	}
	final := onlyTrace(t, svc)
	if final.Status != livetrace.StatusCanceled {
		t.Fatalf("status = %s", final.Status)
	}
	logged, _ := svc.logSvc.ListLogs(10, 0)
	if len(logged) != 1 || logged[0].Status != "failure" || logged[0].RequestID != final.RequestID {
		t.Fatalf("persisted log not kept for canceled request: %+v", logged)
	}
}

func TestLiveTraceBroadcastsWithoutBodies(t *testing.T) {
	const secret = "ultra-secret-prompt-text"
	// The upstream holds the response until the test releases it. The hub
	// coalesces intermediate states by design (latest snapshot wins), so a
	// request that completes instantly is only guaranteed to broadcast its
	// terminal state; holding the request in flight is what makes the
	// running broadcast observable here.
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseUpstream()
	upstream := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = io.ReadAll(r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 5; i++ {
			_, _ = io.WriteString(w, "data: {\"id\":\"s\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"response-body-text\"}}]}\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	svc := newResilienceGateway(t, []testChannel{{id: "ch_one", url: upstream.srv.URL}}, nil)
	sink := &traceSink{}
	svc.LiveTraces().SetSink(sink.add)
	t.Cleanup(svc.LiveTraces().Close)

	body := strings.Replace(resilienceChatBody(true), "ping", secret, 1)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postChat(t, svc, body) }()
	// While the upstream holds, the request stays in the running state and
	// the dispatcher must deliver it.
	waitTrace(t, "running broadcast", func() bool {
		for _, snap := range sink.all() {
			if snap.Status == livetrace.StatusRunning {
				return true
			}
		}
		return false
	})
	releaseUpstream()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not complete after the upstream was released")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	waitTrace(t, "terminal broadcast", func() bool {
		snaps := sink.all()
		return len(snaps) > 0 && snaps[len(snaps)-1].Status == livetrace.StatusSuccess
	})
	sawRunning, sawCommitted := false, false
	var lastSeq uint64
	for _, snap := range sink.all() {
		raw, _ := json.Marshal(snap)
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "response-body-text") {
			t.Fatalf("broadcast carried a request/response body: %s", raw)
		}
		if snap.Seq <= lastSeq {
			t.Fatalf("broadcast out of order: seq %d after %d", snap.Seq, lastSeq)
		}
		lastSeq = snap.Seq
		sawRunning = sawRunning || snap.Status == livetrace.StatusRunning
		sawCommitted = sawCommitted || snap.Status == livetrace.StatusCommitted
	}
	if !sawRunning {
		t.Fatal("running state was never broadcast")
	}
	_ = sawCommitted // commit and success may coalesce for a fast upstream
}

func TestUntrackedServiceLiteralStillForwards(t *testing.T) {
	backup := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) { replyOK(w, r, "ok") })
	svc := newResilienceGateway(t, []testChannel{{id: "ch", url: backup.srv.URL}}, nil)
	svc.liveTraces = nil // bare literals in older tests have no hub
	rec := postChatCtx(context.Background(), svc, resilienceChatBody(true))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := svc.LiveTraces().List(); len(got) != 0 {
		t.Fatalf("nil hub listed %d requests", len(got))
	}
}

// "Cancel request" while the response is streaming cuts the stream; both the live trace and the
// persisted log must record it as canceled/failure, not success.
func TestCancelWhileStreamingIsNotRecordedAsSuccess(t *testing.T) {
	upstream := newScriptedUpstream(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"s\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"partial\"}}]}\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done() // never finishes on its own
	})
	svc := newResilienceGateway(t, []testChannel{{id: "ch_stream", url: upstream.srv.URL}}, nil)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postChat(t, svc, resilienceChatBody(true)) }()
	var snap livetrace.Snapshot
	waitTrace(t, "stream to be committed", func() bool {
		list := svc.LiveTraces().List()
		if len(list) != 1 {
			return false
		}
		snap = list[0]
		return snap.Status == livetrace.StatusCommitted
	})
	if err := svc.LiveTraces().CancelRequest(snap.RequestID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream still running after cancel")
	}
	final := onlyTrace(t, svc)
	if final.Status != livetrace.StatusCanceled {
		t.Fatalf("live trace status = %s, want canceled", final.Status)
	}
	logged, _ := svc.logSvc.ListLogs(10, 0)
	if len(logged) != 1 || logged[0].Status != "failure" || logged[0].ErrorCode == nil || *logged[0].ErrorCode != "client_canceled" {
		t.Fatalf("persisted log must record the cut stream as a canceled failure: %+v", logged)
	}
}

// A relay hop of a canceled request is recorded as canceled, matching forwardPass.
func TestGrantRelayHopOfCanceledRequestIsCanceled(t *testing.T) {
	relay := hangingUpstream(t)
	svc := newResilienceGateway(t, []testChannel{{id: "ch", url: relay.srv.URL}}, nil)
	lt, ctx := svc.LiveTraces().Begin(context.Background(), livetrace.BeginInfo{RequestID: "req_grant"})

	errc := make(chan error, 1)
	go func() {
		_, err := svc.forwardViaGrantTraced(ctx, "grant://g1", relay.srv.URL, "g1", "openai", "m", "/v1/chat/completions", []byte(`{}`))
		errc <- err
	}()
	waitTrace(t, "relay round to be sending", func() bool {
		s, _ := svc.LiveTraces().Get("req_grant")
		return s.Sending
	})
	if err := svc.LiveTraces().CancelRequest("req_grant"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := <-errc; err == nil {
		t.Fatal("canceled relay call must fail")
	}
	s, _ := svc.LiveTraces().Get("req_grant")
	if len(s.RouteSteps) != 1 || s.RouteSteps[0].Status != "canceled" {
		t.Fatalf("relay hop status: %+v", s.RouteSteps)
	}
	lt.Finish(livetrace.Outcome{Status: livetrace.StatusFailure})
}
