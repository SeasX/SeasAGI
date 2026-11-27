package mcp

import "github.com/SeasAGI/SeasAGI-Client/internal/usage"

// MAG-11: bridge tool-call statistics into the unified usage stream.
//
// internal/usage does not import internal/mcp (it only depends on internal/
// logging), so this one-way import introduces no cycle. The Router itself keeps
// using the callback-only ToolUsageRecorder; this adapter is opt-in sugar.

// UsageRecorder is the minimal surface of usage.Service needed to record a tool
// call. *usage.Service satisfies it directly.
type UsageRecorder interface {
	RecordUsageV2(detail usage.UsageDetail) float64
}

// UsageServiceRecorder adapts a usage recorder to a ToolUsageRecorder so that
// MCP tool calls show up in the unified usage stream (MAG-11).
//
// Tool calls carry no token counts, so each call is recorded under the synthetic
// model "mcp:<server>/<tool>" together with its wall-clock latency. isError is
// part of the recorder signature but has no field on a usage record; error
// accounting stays in Router.Stats. A nil recorder yields a nil ToolUsageRecorder
// so callers can install it unconditionally.
func UsageServiceRecorder(svc UsageRecorder) ToolUsageRecorder {
	if svc == nil {
		return nil
	}
	return func(server, tool string, durationMs int64, isError bool) {
		svc.RecordUsageV2(usage.UsageDetail{
			ChannelID:   "mcp:" + server,
			ChannelName: server,
			Model:       "mcp:" + namespace(server, tool),
			LatencyMs:   durationMs,
		})
	}
}
