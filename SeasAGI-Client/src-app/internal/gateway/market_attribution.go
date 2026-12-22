package gateway

import "context"

// marketAttribution carries the Token Market reconciliation ids of a
// single request: the grant and the relay's billing request id. The
// seller node entry point injects it from the relay's signed headers
// before running the local chain; the buyer grant branches inside
// handleChat fill the same pair in directly. The deferred log and
// usage writes read it so local records carry the ids the platform
// ledger uses (P0 reconciliation).
type marketAttribution struct {
	GrantID        string
	RelayRequestID string
}

type marketAttributionCtxKey struct{}

// withMarketAttribution returns a context carrying the attribution.
func withMarketAttribution(ctx context.Context, attr marketAttribution) context.Context {
	return context.WithValue(ctx, marketAttributionCtxKey{}, attr)
}

// marketAttributionFromContext extracts the attribution injected by
// the node entry point; empty strings when the request did not come
// through it.
func marketAttributionFromContext(ctx context.Context) (grantID, relayRequestID string) {
	if attr, ok := ctx.Value(marketAttributionCtxKey{}).(marketAttribution); ok {
		return attr.GrantID, attr.RelayRequestID
	}
	return "", ""
}
