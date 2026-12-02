// Package channelsync 把控制面下发的通道快照合并进数据面的本地通道存储，
// 打通「平台管理面配置通道 → relay 数据面按该通道选路」的链路。
//
// 设计约束：
//   - 快照不含上游凭证（平台侧刻意不跨服务传递 api_key），因此合并进来的通道
//     只带 base_url / models / enabled；转发时若本地没有对应凭证，上游会返回
//     401/403，这属于预期行为，由运维在本地补齐凭证。
//   - 只新增本地不存在的通道。本地已有通道（含运维手工配置的凭证、权重、
//     只读、健康状态）一律不被覆盖，避免控制面刷新把本地运维状态冲掉。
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

// defaultIntervalSec 是快照合并周期；与 policy 缓存周期解耦，
// 因为合并要落盘，频率过高会放大 DB 写入。
const defaultIntervalSec = 60

// intervalFromEnv 读取 CHANNEL_SYNC_INTERVAL_SEC，<=0 时回退默认值。
func intervalFromEnv() time.Duration {
	sec := defaultIntervalSec
	if v := os.Getenv("CHANNEL_SYNC_INTERVAL_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			sec = n
		}
	}
	return time.Duration(sec) * time.Second
}

// Start 启动后台合并循环：立即合并一次，随后按周期合并。
// 返回的 stop 幂等，供进程退出时调用。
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

// MergeOnce 执行一次快照合并，返回新增的通道数。
// 快照为空（控制面尚未就绪或拉取失败）时不做任何改动。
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
			// 控制面快照无凭证：健康检查会把它标记为不健康，选路自动跳过，
			// 直到运维在本地补齐 api_key 且探测通过。
			Health: channel.HealthStatus{Healthy: false, Error: "awaiting local credentials"},
		})
		added++
	}
	if added > 0 {
		logging.Infof("channel sync merged %d channel(s) from control plane", added)
	}
	return added
}
