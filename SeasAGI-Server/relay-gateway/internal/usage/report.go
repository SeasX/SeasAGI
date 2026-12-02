// Package usage 负责把数据面的请求用量异步回传控制面，
// 使平台侧的用户用量统计能够反映真实经过 relay 的流量。
//
// 设计约束：
//   - 上报是旁路：失败只记日志，绝不影响已经完成的转发响应。
//   - request_id 复用 trace_id，天然幂等（平台侧 INSERT OR IGNORE）。
//   - 社区版不解析上游响应体，token 数留 0；请求数、模型、状态码、时延仍准确。
package usage

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
)

// reportTimeout 是单次上报的超时；上报在独立 goroutine 中执行，不占用请求路径。
const reportTimeout = 5 * time.Second

var reportClient = &http.Client{Timeout: reportTimeout}

// Event 是回传控制面的用量事件，字段对齐 platform-api 的 usage.UsageEvent。
type Event struct {
	RequestID   string `json:"request_id"`
	UserID      string `json:"user_id"`
	DeviceID    string `json:"device_id,omitempty"`
	ChannelID   string `json:"channel_id"`
	Model       string `json:"model"`
	Capability  string `json:"capability,omitempty"`
	InputTokens int    `json:"input_tokens"`
	OutputToken int    `json:"output_tokens"`
	LatencyMs   int    `json:"latency_ms"`
	StatusCode  int    `json:"status_code"`
}

// internalToken 与 policy 包保持同一解析顺序：优先 INTERNAL_API_TOKEN，
// 回退 ADMIN_SECRET；两者皆空则 fail-closed 不上报。
func internalToken() string {
	if token := strings.TrimSpace(os.Getenv("INTERNAL_API_TOKEN")); token != "" {
		return token
	}
	return strings.TrimSpace(os.Getenv("ADMIN_SECRET"))
}

// platformURL 返回控制面地址，未配置时回退本机默认端口。
func platformURL() string {
	if v := strings.TrimSpace(os.Getenv("PLATFORM_API_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:9318"
}

// ReportAsync 在后台上报一条用量事件；必填字段不全或缺少内部令牌时静默跳过。
func ReportAsync(ev Event) {
	token := internalToken()
	if token == "" || ev.RequestID == "" || ev.UserID == "" || ev.ChannelID == "" || ev.Model == "" {
		return
	}
	go func() {
		body, err := json.Marshal(ev)
		if err != nil {
			return
		}
		req, err := http.NewRequest(http.MethodPost, platformURL()+"/api/v1/internal/usage", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := reportClient.Do(req)
		if err != nil {
			logging.Warningf("usage report failed (request_id=%s): %v", ev.RequestID, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			logging.Warningf("usage report rejected with status %d (request_id=%s)", resp.StatusCode, ev.RequestID)
		}
	}()
}
