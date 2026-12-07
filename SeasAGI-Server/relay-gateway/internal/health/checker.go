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
		// A single probe failure is not fatal: three consecutive failures are required to mark a channel unhealthy, so a momentary blip does not make routing skip the whole channel.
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

// healthClient does not follow redirects: a poisoned BaseURL must not use a 30x to steer the probe to another host.
var healthClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// checkOne builds the probe per channel protocol, so Anthropic/Gemini are not misjudged as unhealthy because of their different auth styles:
//   - anthropic: GET {base}/v1/models + x-api-key + anthropic-version
//   - gemini/vertex/google: GET {base}/models?key=... (base usually already contains /v1beta)
//   - others: GET {base}/v1/models + Authorization: Bearer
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

	// A 429 means the channel is reachable but rate limited and should not be marked unhealthy (which would trigger unnecessary channel switching).
	healthy := (resp.StatusCode >= 200 && resp.StatusCode < 400) || resp.StatusCode == http.StatusTooManyRequests
	if !healthy {
		logging.Warningf("health check unhealthy for %s: status %d", baseURL, resp.StatusCode)
	}
	return healthy, resp.StatusCode, ""
}
