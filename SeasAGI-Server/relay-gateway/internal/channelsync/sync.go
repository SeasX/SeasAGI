// Package channelsync merges channel snapshots issued by the control plane into the data plane's local channel store,
// wiring the "channels configured on the platform → relay data plane routes by that channel" path.
//
// Design constraints:
//   - A snapshot carries no upstream credentials (the platform deliberately never passes api_key across services), so merged
//     channels only have base_url / models / enabled; if the local side has no credential for a channel, the upstream returns
//     401/403. That is expected behavior; operators add the credential locally.
//   - Only channels missing locally are added. Existing channels (including operator-configured credentials, weights,
//     read-only flags, and health state) are never overwritten, so a control-plane refresh cannot wipe local operational state.
package channelsync

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/policy"
)

// defaultIntervalSec is the snapshot merge interval; it is decoupled from the policy cache interval
// because merging writes to disk, and a high frequency would amplify database writes.
const defaultIntervalSec = 60

// intervalFromEnv reads CHANNEL_SYNC_INTERVAL_SEC and falls back to the default when <=0.
func intervalFromEnv() time.Duration {
	sec := defaultIntervalSec
	if v := os.Getenv("CHANNEL_SYNC_INTERVAL_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			sec = n
		}
	}
	return time.Duration(sec) * time.Second
}

// Start launches the background merge loop: one merge immediately, then one per interval.
// The returned stop function is idempotent and can be called on shutdown.
func Start(ctx context.Context, store *channel.Store) (stop func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(intervalFromEnv())
		defer ticker.Stop()
		MergeOnce(store, policy.GetChannels())
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				MergeOnce(store, policy.GetChannels())
			}
		}
	}()
	return func() {
		<-done
	}
}

// MergeOnce performs one snapshot merge and returns the number of channels added.
// An empty snapshot (control plane not ready or fetch failed) changes nothing.
func MergeOnce(store *channel.Store, snapshots []policy.ChannelSnapshot) int {
	if store == nil {
		return 0
	}
	added := 0
	for _, snap := range snapshots {
		if snap.ChannelID == "" || snap.BaseURL == "" {
			continue
		}
		if _, exists := store.GetChannel(snap.ChannelID); exists {
			continue
		}
		store.AddChannel(channel.Channel{
			ChannelID:    snap.ChannelID,
			ProviderType: snap.ProviderType,
			DisplayName:  snap.ChannelID,
			BaseURL:      snap.BaseURL,
			Enabled:      snap.Enabled,
			Models:       snap.Models,
			// Control-plane snapshots carry no credentials: health checks mark those channels unhealthy and routing skips them
			// until an operator adds an api_key locally and probing succeeds.
			Health: channel.HealthStatus{Healthy: false, Error: "awaiting local credentials"},
		})
		added++
	}
	if added > 0 {
		logging.Infof("channel sync merged %d channel(s) from control plane", added)
	}
	return added
}
