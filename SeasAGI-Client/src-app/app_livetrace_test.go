package main

import (
	"context"
	"errors"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
)

// Without a Wails runtime context (unit tests, headless mode) the live trace stream must degrade to
// a no-op instead of reaching runtime.EventsEmit, which calls log.Fatalf on foreign contexts.
func TestLiveTraceStreamWithoutWailsContextIsNoop(t *testing.T) {
	app := newTestApp(t)
	for _, ctx := range []context.Context{nil, context.Background()} {
		if wailsEventsAvailable(ctx) {
			t.Fatal("a non-Wails context must not be treated as an events runtime")
		}
		app.startLiveTraceStream(ctx)
	}
	// A request still traces fine (and nothing is emitted).
	hub := app.gatewaySvc.LiveTraces()
	r, ctx := hub.Begin(context.Background(), livetrace.BeginInfo{RequestID: "req_app"})
	_, round := r.StartRound(ctx, livetrace.StepInfo{ChannelID: "ch"})

	list := app.ListActiveRequestTraces()
	if len(list) != 1 || list[0].RequestID != "req_app" || !list[0].Sending {
		t.Fatalf("unexpected snapshot: %+v", list)
	}
	if err := app.InterruptActiveRound("req_app", 0); err == nil {
		t.Fatal("round 0 must be rejected")
	}
	if err := app.InterruptActiveRound("req_app", round); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	r.FinishRound(round, livetrace.StepInterrupted, "interrupted", 1)
	if err := app.CancelActiveRequest(" "); err == nil {
		t.Fatal("blank request id must be rejected")
	}
	if err := app.CancelActiveRequest("req_app"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	r.Finish(livetrace.Outcome{Status: livetrace.StatusFailure})
	if err := app.CancelActiveRequest("req_app"); !errors.Is(err, livetrace.ErrNotFound) {
		t.Fatalf("cancel after finish: %v", err)
	}
	if got := app.ListActiveRequestTraces(); len(got) != 1 || got[0].Status != livetrace.StatusCanceled {
		t.Fatalf("finished request should stay visible as canceled: %+v", got)
	}
}

func TestLiveTraceBindingsWithoutGateway(t *testing.T) {
	app := &App{}
	if got := app.ListActiveRequestTraces(); got == nil || len(got) != 0 {
		t.Fatalf("expected an empty, non-nil list, got %#v", got)
	}
	if err := app.CancelActiveRequest("x"); !errors.Is(err, livetrace.ErrNotFound) {
		t.Fatalf("cancel: %v", err)
	}
	if err := app.InterruptActiveRound("x", 1); !errors.Is(err, livetrace.ErrNotFound) {
		t.Fatalf("interrupt: %v", err)
	}
	app.startLiveTraceStream(nil)
}
