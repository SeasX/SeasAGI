package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
)

// liveTraceEventName is the Wails event carrying one in-flight request snapshot (routing metadata
// only, never request/response bodies) each time its state changes.
const liveTraceEventName = "gateway:trace_update"

// wailsEventsAvailable reports whether ctx is a live Wails runtime context. runtime.EventsEmit
// calls log.Fatalf on any other context (nil, tests, headless mode), so every emit checks first.
func wailsEventsAvailable(ctx context.Context) bool {
	return ctx != nil && ctx.Value("events") != nil
}

// startLiveTraceStream forwards gateway live-trace updates to the frontend. Delivery runs on the
// hub's dispatcher goroutine, never on the request path.
func (a *App) startLiveTraceStream(ctx context.Context) {
	if a.gatewaySvc == nil || !wailsEventsAvailable(ctx) {
		return
	}
	a.gatewaySvc.LiveTraces().SetSink(func(snap livetrace.Snapshot) {
		runtime.EventsEmit(ctx, liveTraceEventName, snap)
	})
}

// ListActiveRequestTraces returns the in-flight requests plus recently finished ones (newest
// first), the initial snapshot for the log page before it subscribes to gateway:trace_update.
func (a *App) ListActiveRequestTraces() []livetrace.Snapshot {
	if a.gatewaySvc == nil {
		return []livetrace.Snapshot{}
	}
	return a.gatewaySvc.LiveTraces().List()
}

// InterruptActiveRound aborts the upstream attempt of the given round of an in-flight request, so
// the gateway fails over to the next candidate channel right away. A round that already finished
// is left alone (the click arrived too late) and reported as an error.
func (a *App) InterruptActiveRound(requestID string, round int) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || round < 1 {
		return fmt.Errorf("invalid request id or round")
	}
	if a.gatewaySvc == nil {
		return livetrace.ErrNotFound
	}
	return a.gatewaySvc.LiveTraces().Interrupt(requestID, round)
}

// CancelActiveRequest cancels an in-flight request entirely (waiting, current attempt and retries).
func (a *App) CancelActiveRequest(requestID string) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return fmt.Errorf("invalid request id")
	}
	if a.gatewaySvc == nil {
		return livetrace.ErrNotFound
	}
	return a.gatewaySvc.LiveTraces().CancelRequest(requestID)
}
