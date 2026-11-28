package health

import (
	"net/http"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
)

type Checker struct {
	store    *channel.Store
	interval time.Duration
	stopCh   chan struct{}
	mu       sync.Mutex
}

func NewChecker(store *channel.Store, interval time.Duration) *Checker {
	if interval == 0 {
		interval = 60 * time.Second
	}
	return &Checker{
		store:    store,
		interval: interval,
		stopCh:   make(chan struct{}),
	}
}

func (h *Checker) Start() {
	go h.loop()
}

func (h *Checker) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case h.stopCh <- struct{}{}:
	default:
	}
}

func (h *Checker) loop() {
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()

	h.checkAll()

	for {
		select {
		case <-ticker.C:
			h.checkAll()
		case <-h.stopCh:
			return
		}
	}
}

func (h *Checker) checkAll() {
	channels := h.store.ListEnabledChannels()
	for _, ch := range channels {
		healthy, statusCode, errStr := h.checkOne(ch.ProviderType, ch.BaseURL, ch.APIKey)
		consecFail := 0
		if !healthy {
			consecFail = ch.Health.ConsecFail + 1
		}
		// 单次探测失败不立即判死：连续 3 次失败才标记 unhealthy，避免瞬时抖动导致整条通道被路由跳过。
		healthyFlag := healthy
		if !healthy && consecFail < 3 {
			healthyFlag = ch.Health.Healthy
		}
		h.store.UpdateHealth(ch.ChannelID, channel.HealthStatus{
			Healthy:    healthyFlag,
			StatusCode: statusCode,
			Error:      errStr,
			ConsecFail: consecFail,
		})
	}
}

// healthClient 不跟随重定向：被污染的 BaseURL 不能借 30x 把探针引向其他主机。
var healthClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// checkOne 按通道协议构造探针，避免 Anthropic/Gemini 因鉴权方式不同被误判为不健康：
//   - anthropic：GET {base}/v1/models + x-api-key + anthropic-version
//   - gemini/vertex/google：GET {base}/models?key=...（base 通常已含 /v1beta）
//   - 其余：GET {base}/v1/models + Authorization: Bearer
func (h *Checker) checkOne(providerType, baseURL, apiKey string) (bool, int, string) {
	base := strings.TrimRight(baseURL, "/")
	provider := strings.ToLower(providerType)

	checkURL := base + "/v1/models"
	headers := map[string]string{}
	switch {
	case strings.Contains(provider, "anthropic"):
		if apiKey != "" {
			headers["x-api-key"] = apiKey
		}
		headers["anthropic-version"] = "2023-06-01"
	case strings.Contains(provider, "gemini") || strings.Contains(provider, "vertex") || strings.Contains(provider, "google"):
		checkURL = base + "/models"
		if apiKey != "" {
			checkURL += "?key=" + neturl.QueryEscape(apiKey)
		}
	default:
		if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
	}

	req, err := http.NewRequest(http.MethodGet, checkURL, nil)
	if err != nil {
		return false, 0, err.Error()
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := healthClient.Do(req)
	if err != nil {
		logging.Errorf("health check failed for %s: %v", baseURL, err)
		return false, 0, err.Error()
	}
	defer resp.Body.Close()

	// 429 说明通道可达但被限流，不应判定为不健康（否则会触发不必要的通道切换）。
	healthy := (resp.StatusCode >= 200 && resp.StatusCode < 400) || resp.StatusCode == http.StatusTooManyRequests
	if !healthy {
		logging.Warningf("health check unhealthy for %s: status %d", baseURL, resp.StatusCode)
	}
	return healthy, resp.StatusCode, ""
}
