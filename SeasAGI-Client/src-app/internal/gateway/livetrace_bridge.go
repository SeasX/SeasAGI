package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway/livetrace"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
)

// interruptedStatus labels an upstream attempt aborted from the log page ("interrupt this round").
const interruptedStatus = livetrace.StepInterrupted

var lastRequestNano atomic.Int64

// newRequestID returns a process-unique id in the historical "req_<unix nanos>" format. The live
// trace and the persisted log share it, so the log page can merge a finished live entry with its
// history record.
func newRequestID() string {
	for {
		now := time.Now().UnixNano()
		last := lastRequestNano.Load()
		if now <= last {
			now = last + 1
		}
		if lastRequestNano.CompareAndSwap(last, now) {
			return fmt.Sprintf("req_%d", now)
		}
	}
}

// traceStepInfo describes a routing candidate for the live trace.
func traceStepInfo(step routing.PlanStep, withinStep bool) livetrace.StepInfo {
	return livetrace.StepInfo{
		ChannelID:      step.Channel.ChannelID,
		UpstreamModel:  step.UpstreamModel,
		TargetProtocol: step.Channel.ProviderType,
		StepRole:       step.StepRole,
		WithinStep:     withinStep,
	}
}

// traceStepsFromLog converts persisted route steps into live steps (used when no hop was observed
// live, e.g. fusion).
func traceStepsFromLog(steps []logs.RouteStep) []livetrace.Step {
	if len(steps) == 0 {
		return nil
	}
	out := make([]livetrace.Step, 0, len(steps))
	for _, st := range steps {
		out = append(out, livetrace.Step{
			ChannelID:     st.ChannelID,
			UpstreamModel: st.UpstreamModel,
			StepRole:      st.StepRole,
			WithinStep:    st.WithinStep,
			Status:        st.Status,
			Error:         st.Error,
			LatencyMs:     st.LatencyMs,
		})
	}
	return out
}

// finishLiveTrace finalizes the live trace once the handler is done. outcome holds what the
// persisted-log defer decided; when it is empty (early return before routing) the verdict comes from
// the response status that reached the client.
func finishLiveTrace(lt *livetrace.Request, capture *usageCapture, ctx context.Context, outcome livetrace.Outcome) {
	if lt == nil {
		return
	}
	httpStatus, _, usageObj, _ := capture.usageSnapshot()
	if outcome.Status == "" {
		if httpStatus > 0 && httpStatus < http.StatusBadRequest {
			outcome.Status = livetrace.StatusSuccess
		} else {
			outcome.Status = livetrace.StatusFailure
		}
	}
	if outcome.Status != livetrace.StatusSuccess && ctx.Err() != nil {
		outcome.Status = livetrace.StatusCanceled
		if outcome.Error == "" {
			outcome.Error = "request canceled"
		}
	}
	outcome.HTTPStatus = httpStatus
	if outcome.Usage == nil && usageObj != nil {
		outcome.Usage = &livetrace.Usage{
			InputTokens:  tokenValue(usageObj, "prompt_tokens", "input_tokens"),
			OutputTokens: tokenValue(usageObj, "completion_tokens", "output_tokens"),
		}
	}
	lt.Finish(outcome)
}

// canceledResult builds the error code/message recorded when a request is canceled (client gone or
// "cancel request" on the log page). Status 499 matches clientCanceledError.
func canceledResult(cause error) (code, message string) {
	var pe *providers.ProviderError
	if errors.As(clientCanceledError(cause), &pe) {
		return pe.Type, pe.Message
	}
	return "client_canceled", "request canceled by client"
}

// forwardViaGrantTraced wraps forwardViaGrant in a live-trace round, so relay attempts show up hop
// by hop and can be interrupted like any other upstream attempt.
func (s *Service) forwardViaGrantTraced(ctx context.Context, channelID, relayURL, grantID string, sourceFormat protocol.Format,
	upstreamModel, requestedPath string, bodyBytes []byte) (*http.Response, error) {
	lt := livetrace.FromContext(ctx)
	start := time.Now()
	roundCtx, round := lt.StartRound(ctx, livetrace.StepInfo{
		ChannelID:      channelID,
		UpstreamModel:  upstreamModel,
		TargetProtocol: string(sourceFormat),
	})
	resp, err := s.forwardViaGrant(roundCtx, relayURL, grantID, sourceFormat, upstreamModel, requestedPath, bodyBytes)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		// Same hop statuses as forwardPass: a canceled request is not a relay failure.
		status := "failure"
		switch {
		case ctx.Err() != nil:
			status = "canceled"
		case lt.Interrupted(round):
			status = interruptedStatus
		}
		lt.FinishRound(round, status, s.sanitizeClientError(err.Error()), latency)
		return nil, err
	}
	lt.FinishRound(round, "success", "", latency)
	return resp, nil
}
