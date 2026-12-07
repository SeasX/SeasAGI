// Package usage reports data-plane request usage back to the control plane asynchronously,
// so platform-side user usage statistics reflect the traffic that actually passed through the relay.
//
// Design constraints:
//   - Reporting is a side channel: failures are only logged and never affect the already-completed forwarded response.
//   - request_id reuses trace_id, making it naturally idempotent (platform-side INSERT OR IGNORE).
//   - The community edition does not parse the upstream response body, so token counts stay 0; request counts, models, status codes, and latency remain accurate.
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

// reportTimeout is the timeout for a single report; reporting runs in its own goroutine and is off the request path.
const reportTimeout = 5 * time.Second

var reportClient = &http.Client{Timeout: reportTimeout}

// Event is a usage event reported to the control plane, with fields aligned to platform-api's usage.UsageEvent.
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

// internalToken follows the same resolution order as the policy package: INTERNAL_API_TOKEN first,
// then ADMIN_SECRET; when both are empty it fails closed and reports nothing.
func internalToken() string {
	if token := strings.TrimSpace(os.Getenv("INTERNAL_API_TOKEN")); token != "" {
		return token
	}
	return strings.TrimSpace(os.Getenv("ADMIN_SECRET"))
}

// platformURL returns the control-plane address, falling back to the local default port when unset.
func platformURL() string {
	if v := strings.TrimSpace(os.Getenv("PLATFORM_API_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:9318"
}

// ReportAsync reports one usage event in the background; it silently skips when required fields are missing or the internal token is absent.
// Once the persistent outbox is initialized, events are persisted first and re-delivered by the worker (P2-4); otherwise it stays fire-and-forget.
func ReportAsync(ev Event) {
	token := internalToken()
	if token == "" || !validEvent(ev) {
		return
	}
	if outbox := GetOutbox(); outbox != nil {
		outbox.Enqueue(ev)
		return
	}
	go func() {
		postEvent(ev, token)
	}()
}

// postEvent sends one usage event and reports whether the platform accepted it.
// 2xx means accepted; 401/403/429/5xx are retryable failures; any other 4xx is a permanent rejection.
func postEvent(ev Event, token string) bool {
	body, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	req, err := http.NewRequest(http.MethodPost, platformURL()+"/api/v1/internal/usage", bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := reportClient.Do(req)
	if err != nil {
		logging.Warningf("usage report failed (request_id=%s): %v", ev.RequestID, err)
		return false
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return true
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		logging.Warningf("usage report retryable failure with status %d (request_id=%s)", resp.StatusCode, ev.RequestID)
		return false
	default:
		logging.Warningf("usage report rejected with status %d (request_id=%s), dropping", resp.StatusCode, ev.RequestID)
		return true
	}
}
