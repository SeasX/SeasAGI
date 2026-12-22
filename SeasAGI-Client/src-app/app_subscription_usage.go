package main

import (
	"context"
	"fmt"

	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// GetSubscriptionUsage probes the subscription plan windows for
// an already-saved channel (PX-16 iteration 19): how much of the
// 5-hour and 7-day windows is used, and when they reset. Only
// Claude subscription channels expose a probe endpoint today;
// other vendors return an explicit error. The result carries
// percentages and timestamps only, never token plaintext.
func (a *App) GetSubscriptionUsage(channelID string) (*providers.SubscriptionUsage, error) {
	ch, ok := a.configSvc.GetChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("channel not found")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.gatewaySvc.SubscriptionUsage(ctx, ch)
}
