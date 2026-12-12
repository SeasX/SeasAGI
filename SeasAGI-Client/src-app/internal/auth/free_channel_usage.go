package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// freeChannelIDCacheTTL keeps the provider -> catalog id map warm without refetching on
// every served request. The catalog is small and changes rarely.
const freeChannelIDCacheTTL = 10 * time.Minute

var errFreeChannelUsageRejected = errors.New("free channel usage rejected by server")

// ReportFreeChannelUsage tells the enterprise server that this client served one request
// from a free channel. The server owns the daily ledger; this call is best-effort and
// returns an error only so the caller can log it.
func (s *Service) ReportFreeChannelUsage(ctx context.Context, providerID string) error {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" || !s.IsLoggedIn() {
		return nil
	}
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id, err := s.freeChannelIDFor(ctx, enterpriseURL, providerID)
	if err != nil || id <= 0 {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]int{"count": 1})
	endpoint := strings.TrimRight(enterpriseURL, "/") + "/public/free-channels/" + strconv.Itoa(id) + "/usage"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := s.GetPlatformToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return errFreeChannelUsageRejected
	}
	// The first successfully served free-channel request is the funnel's activation point.
	s.firstSuccessOnce.Do(func() {
		_ = s.TrackFunnelEvent(ctx, "first_request_success", 0, "gateway")
	})
	return nil
}

// TrackFunnelEvent posts one content-free funnel event to the enterprise server.
func (s *Service) TrackFunnelEvent(ctx context.Context, event string, channelID int, source string) error {
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]interface{}{
		"event":      event,
		"channel_id": channelID,
		"source":     source,
	})
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		strings.TrimRight(enterpriseURL, "/")+"/public/funnel-events", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := s.GetPlatformToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return errFreeChannelUsageRejected
	}
	return nil
}

// freeChannelIDFor resolves a provider id to the catalog row id, caching the mapping for
// a short window so a burst of requests does not refetch the catalog each time.
func (s *Service) freeChannelIDFor(ctx context.Context, enterpriseURL, providerID string) (int, error) {
	s.freeChannelMu.Lock()
	if s.freeChannelIDs != nil && time.Since(s.freeChannelIDsAt) < freeChannelIDCacheTTL {
		id := s.freeChannelIDs[providerID]
		s.freeChannelMu.Unlock()
		return id, nil
	}
	s.freeChannelMu.Unlock()

	channels, err := s.fetchFreeChannelsFromPath(ctx, enterpriseURL, "/public/free-channels", "")
	if err != nil {
		return 0, err
	}
	ids := make(map[string]int, len(channels))
	for _, raw := range channels {
		provider, _ := raw["provider_id"].(string)
		provider = strings.TrimSpace(provider)
		if provider == "" {
			continue
		}
		if id, ok := raw["id"].(float64); ok && id > 0 {
			ids[provider] = int(id)
		}
	}
	s.freeChannelMu.Lock()
	s.freeChannelIDs = ids
	s.freeChannelIDsAt = time.Now()
	s.freeChannelMu.Unlock()
	return ids[providerID], nil
}

// ReportSponsorEvent records one impression or click on a sponsored free channel (P2-2).
// Best effort: it never blocks rendering the free channel list.
func (s *Service) ReportSponsorEvent(ctx context.Context, providerID, kind string) error {
	providerID = strings.TrimSpace(providerID)
	kind = strings.TrimSpace(kind)
	if providerID == "" || (kind != "impression" && kind != "click") {
		return nil
	}
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id, err := s.freeChannelIDFor(ctx, enterpriseURL, providerID)
	if err != nil || id <= 0 {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"kind": kind, "source": "token_market"})
	endpoint := strings.TrimRight(enterpriseURL, "/") + "/public/free-channels/" + strconv.Itoa(id) + "/sponsor-event"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := s.GetPlatformToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return errFreeChannelUsageRejected
	}
	return nil
}

// GetFreeChannelRewards fetches the caller's invite code, streak and reward breakdown (P2-1).
func (s *Service) GetFreeChannelRewards(ctx context.Context) (map[string]any, error) {
	if !s.IsLoggedIn() {
		return nil, errors.New("请先登录")
	}
	return s.freeChannelRewardRequest(ctx, http.MethodGet, "/free-channels/rewards", nil)
}

// RedeemInviteCode redeems an invite code and returns the granted bonus breakdown.
func (s *Service) RedeemInviteCode(ctx context.Context, code string) (map[string]any, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, errors.New("邀请码不能为空")
	}
	if !s.IsLoggedIn() {
		return nil, errors.New("请先登录")
	}
	body, _ := json.Marshal(map[string]string{"code": code})
	return s.freeChannelRewardRequest(ctx, http.MethodPost, "/free-channels/invite/redeem", body)
}

// freeChannelRewardRequest calls an authenticated free-channel reward endpoint on the enterprise server.
func (s *Service) freeChannelRewardRequest(ctx context.Context, method, path string, body []byte) (map[string]any, error) {
	enterpriseURL := enterpriseAPIBaseURL()
	if enterpriseURL == "" {
		return nil, errors.New("未配置企业服务端地址")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, strings.TrimRight(enterpriseURL, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := s.GetPlatformToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result struct {
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if result.Error == "" {
			result.Error = "免费额度奖励请求失败"
		}
		return nil, errors.New(result.Error)
	}
	if result.Data == nil {
		result.Data = map[string]any{}
	}
	return result.Data, nil
}
