package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

// governExplicitTextFields applies the same entity/injection governance used by
// the chat main chain to the explicit textual fields of a non-chat request
// (MAG-5). It returns the (possibly rewritten) body and ok=false — after
// writing the JSON error — when the request must be rejected.
func (s *Service) governExplicitTextFields(w http.ResponseWriter, bodyBytes []byte, raw map[string]any, fields ...string) ([]byte, bool) {
	if s == nil || s.security == nil || raw == nil {
		return bodyBytes, true
	}
	secCfg := s.configSvc.GetSecurityConfig()
	finding, masked := s.security.governTextFields(secCfg, raw, fields...)
	if finding.Block {
		detail := finding.Detail
		if detail == "" {
			detail = "Request blocked by security policy"
		}
		writeJSONError(w, http.StatusBadRequest, detail)
		return bodyBytes, false
	}
	if masked > 0 {
		if out, err := json.Marshal(raw); err == nil {
			bodyBytes = out
		}
	}
	return bodyBytes, true
}

func (s *Service) handleEmbeddings(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}

	var req map[string]any
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	model, _ := req["model"].(string)
	if model == "" {
		writeJSONError(w, http.StatusBadRequest, "model is required")
		return
	}

	if b, ok := s.governExplicitTextFields(w, bodyBytes, req, "input"); !ok {
		return
	} else {
		bodyBytes = b
	}

	channel, err := s.findChannelForModality(model, "embeddings")
	if err != nil {
		s.writeUnsupportedEndpoint(w, model, "/v1/embeddings")
		return
	}
	if !s.checkChannelRateLimit(w, channel.ChannelID) {
		return
	}

	providerCfg, err := s.providerConfigForChannel(*channel)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.sanitizeClientError(err.Error()))
		return
	}

	executor := providers.ResolveExecutor(providerCfg)
	upstreamResp, err := executor.GenericPost(r.Context(), providerCfg, "/v1/embeddings", bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
		return
	}
	defer upstreamResp.Body.Close()

	capture := newUsageCapture(w, false)
	w = capture
	defer s.recordUsageAndTokens(capture, usageMeta{
		ChannelID:   channel.ChannelID,
		ChannelName: channel.DisplayName,
		Model:       model,
		Provider:    channel.ProviderType,
		Headers:     upstreamResp.Headers,
	})

	copyHeaders(w.Header(), upstreamResp.Headers)
	w.WriteHeader(upstreamResp.Status)
	io.Copy(w, upstreamResp.Body)
}

func (s *Service) handleImageGenerations(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}

	var req map[string]any
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	model, _ := req["model"].(string)
	if model == "" {
		model = "dall-e-3"
	}

	if b, ok := s.governExplicitTextFields(w, bodyBytes, req, "prompt"); !ok {
		return
	} else {
		bodyBytes = b
	}

	channel, err := s.findChannelForModality(model, "image")
	if err != nil {
		s.writeUnsupportedEndpoint(w, model, "/v1/images/generations")
		return
	}
	if !s.checkChannelRateLimit(w, channel.ChannelID) {
		return
	}

	providerCfg, err := s.providerConfigForChannel(*channel)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.sanitizeClientError(err.Error()))
		return
	}

	executor := providers.ResolveExecutor(providerCfg)
	upstreamResp, err := executor.GenericPost(r.Context(), providerCfg, "/v1/images/generations", bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
		return
	}
	defer upstreamResp.Body.Close()

	capture := newUsageCapture(w, false)
	w = capture
	defer s.recordUsageAndTokens(capture, usageMeta{
		ChannelID:   channel.ChannelID,
		ChannelName: channel.DisplayName,
		Model:       model,
		Provider:    channel.ProviderType,
		Headers:     upstreamResp.Headers,
	})

	copyHeaders(w.Header(), upstreamResp.Headers)
	w.WriteHeader(upstreamResp.Status)
	io.Copy(w, upstreamResp.Body)
}

func (s *Service) handleTTS(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}

	var req map[string]any
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	model, _ := req["model"].(string)
	if model == "" {
		model = "tts-1"
	}

	if b, ok := s.governExplicitTextFields(w, bodyBytes, req, "input"); !ok {
		return
	} else {
		bodyBytes = b
	}

	channel, err := s.findChannelForModality(model, "tts")
	if err != nil {
		s.writeUnsupportedEndpoint(w, model, "/v1/audio/speech")
		return
	}
	if !s.checkChannelRateLimit(w, channel.ChannelID) {
		return
	}

	providerCfg, err := s.providerConfigForChannel(*channel)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.sanitizeClientError(err.Error()))
		return
	}

	executor := providers.ResolveExecutor(providerCfg)
	upstreamResp, err := executor.GenericPost(r.Context(), providerCfg, "/v1/audio/speech", bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
		return
	}
	defer upstreamResp.Body.Close()

	capture := newUsageCapture(w, false)
	w = capture
	defer s.recordUsageAndTokens(capture, usageMeta{
		ChannelID:   channel.ChannelID,
		ChannelName: channel.DisplayName,
		Model:       model,
		Provider:    channel.ProviderType,
		Headers:     upstreamResp.Headers,
	})

	copyHeaders(w.Header(), upstreamResp.Headers)
	w.WriteHeader(upstreamResp.Status)
	io.Copy(w, upstreamResp.Body)
}

func (s *Service) handleSTT(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	contentType := r.Header.Get("Content-Type")
	var bodyBytes []byte
	var model string

	if strings.HasPrefix(contentType, "multipart/form-data") {
		// The 32MB for multipart is only an in-memory threshold; the overflow spills to temp files; limit the total request body first (CL-S7).
		r.Body = http.MaxBytesReader(w, r.Body, maxMultipartRequestBody)
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Failed to parse multipart form")
			return
		}
		model = r.FormValue("model")
		file, _, err := r.FormFile("file")
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "Missing file field")
			return
		}
		defer file.Close()
		bodyBytes, err = io.ReadAll(file)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "Failed to read file")
			return
		}
	} else {
		var ok bool
		bodyBytes, ok = readLimitedBody(w, r, maxJSONRequestBody)
		if !ok {
			return
		}
		var req map[string]any
		if err := json.Unmarshal(bodyBytes, &req); err == nil {
			if m, ok := req["model"].(string); ok {
				model = m
			}
			if b, ok := s.governExplicitTextFields(w, bodyBytes, req, "prompt"); !ok {
				return
			} else {
				bodyBytes = b
			}
		}
	}

	if model == "" {
		model = "whisper-1"
	}

	channel, err := s.findChannelForModality(model, "stt")
	if err != nil {
		s.writeUnsupportedEndpoint(w, model, "/v1/audio/transcriptions")
		return
	}
	if !s.checkChannelRateLimit(w, channel.ChannelID) {
		return
	}

	providerCfg, err := s.providerConfigForChannel(*channel)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.sanitizeClientError(err.Error()))
		return
	}

	var upstreamHeader http.Header
	capture := newUsageCapture(w, false)
	w = capture
	defer func() {
		s.recordUsageAndTokens(capture, usageMeta{
			ChannelID:   channel.ChannelID,
			ChannelName: channel.DisplayName,
			Model:       model,
			Provider:    channel.ProviderType,
			Headers:     upstreamHeader,
		})
	}()

	if strings.HasPrefix(contentType, "multipart/form-data") {
		upstreamResp, err := s.forwardMultipartSTT(r, providerCfg, model, bodyBytes)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
			return
		}
		defer upstreamResp.Body.Close()
		upstreamHeader = upstreamResp.Header
		copyHeaders(w.Header(), upstreamResp.Header)
		w.WriteHeader(upstreamResp.StatusCode)
		io.Copy(w, upstreamResp.Body)
		return
	}

	executor := providers.ResolveExecutor(providerCfg)
	upstreamResp, err := executor.GenericPost(r.Context(), providerCfg, "/v1/audio/transcriptions", bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
		return
	}
	defer upstreamResp.Body.Close()

	upstreamHeader = upstreamResp.Headers
	copyHeaders(w.Header(), upstreamResp.Headers)
	w.WriteHeader(upstreamResp.Status)
	io.Copy(w, upstreamResp.Body)
}

func (s *Service) findChannelForModality(model string, modality string) (*config.Channel, error) {
	channels, _ := s.configSvc.ListChannels()
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if hasModality(ch.SupportedModalities, modality) {
			for _, m := range ch.Models {
				if m == model {
					return &ch, nil
				}
			}
		}
	}

	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if hasModality(ch.SupportedModalities, modality) || hasModality(ch.SupportedModalities, "chat") {
			return &ch, nil
		}
	}

	return nil, fmt.Errorf("no channel found for model %s with modality %s", model, modality)
}

func hasModality(modalities []string, modality string) bool {
	for _, m := range modalities {
		if m == modality {
			return true
		}
	}
	return false
}

func (s *Service) forwardMultipartSTT(r *http.Request, providerCfg *providers.ProviderConfig, model string, fileBytes []byte) (*http.Response, error) {
	baseURL := providerCfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	url := strings.TrimRight(baseURL, "/") + "/v1/audio/transcriptions"

	var reqBody strings.Builder
	boundary := fmt.Sprintf("----SeasAGIFormBoundary%d", time.Now().UnixNano())
	reqBody.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	reqBody.WriteString(fmt.Sprintf("Content-Disposition: form-data; name=\"model\"\r\n\r\n%s\r\n", model))
	reqBody.WriteString(fmt.Sprintf("--%s\r\n", boundary))
	reqBody.WriteString("Content-Disposition: form-data; name=\"file\"; filename=\"audio.wav\"\r\n")
	reqBody.WriteString("Content-Type: application/octet-stream\r\n\r\n")

	fullBody := make([]byte, 0, reqBody.Len()+len(fileBytes)+100)
	fullBody = append(fullBody, []byte(reqBody.String())...)
	fullBody = append(fullBody, fileBytes...)
	fullBody = append(fullBody, []byte(fmt.Sprintf("\r\n--%s--\r\n", boundary))...)

	httpReq, err := http.NewRequestWithContext(r.Context(), "POST", url, strings.NewReader(string(fullBody)))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", fmt.Sprintf("multipart/form-data; boundary=%s", boundary))
	if providerCfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+providerCfg.APIKey)
	}

	// Shared outbound client: the hop marker and redirect policy
	// apply to this path like every other gateway egress.
	return providers.SharedHTTPClient().Do(httpReq)
}

// writeUnsupportedEndpoint returns a stable unsupported_endpoint error code so clients can degrade accordingly (ENH-8 T5).
func (s *Service) writeUnsupportedEndpoint(w http.ResponseWriter, model, endpoint string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message":  fmt.Sprintf("model %s does not support endpoint %s", model, endpoint),
			"type":     "invalid_request_error",
			"code":     "unsupported_endpoint",
			"endpoint": endpoint,
		},
	})
}

// handleRerank forwards rerank requests (ENH-8 T1).
// It supports both the cohere form (documents: [{text}]) and the together/jina form (documents: [string]),
// passing the request body through to upstream /v1/rerank verbatim and only metering locally by "request count + document tokens".
func (s *Service) handleRerank(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}

	var req map[string]any
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	model, _ := req["model"].(string)
	if model == "" {
		writeJSONError(w, http.StatusBadRequest, "model is required")
		return
	}

	if b, ok := s.governExplicitTextFields(w, bodyBytes, req, "query"); !ok {
		return
	} else {
		bodyBytes = b
	}

	channel, err := s.findChannelForModality(model, "rerank")
	if err != nil {
		s.writeUnsupportedEndpoint(w, model, "/v1/rerank")
		return
	}
	if !s.checkChannelRateLimit(w, channel.ChannelID) {
		return
	}
	providerCfg, err := s.providerConfigForChannel(*channel)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.sanitizeClientError(err.Error()))
		return
	}

	executor := providers.ResolveExecutor(providerCfg)
	upstreamResp, err := executor.GenericPost(r.Context(), providerCfg, "/v1/rerank", bodyBytes)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, s.sanitizeClientError(err.Error()))
		return
	}
	defer upstreamResp.Body.Close()

	// rerank responses usually have no usage, so Always=true ensures at least one request count is recorded;
	// FallbackInputTokens uses the rough estimate of query+documents tokens for usage.
	capture := newUsageCapture(w, false)
	w = capture
	defer s.recordUsageAndTokens(capture, usageMeta{
		ChannelID:           channel.ChannelID,
		ChannelName:         channel.DisplayName,
		Model:               model,
		Provider:            channel.ProviderType,
		Headers:             upstreamResp.Headers,
		Always:              true,
		FallbackInputTokens: estimateRerankTokens(req),
	})

	copyHeaders(w.Header(), upstreamResp.Headers)
	w.WriteHeader(upstreamResp.Status)
	io.Copy(w, upstreamResp.Body)
}

// estimateRerankTokens roughly estimates the rerank query + documents token count (about 4 chars per token).
func estimateRerankTokens(payload map[string]any) int64 {
	var chars int64
	if q, ok := payload["query"].(string); ok {
		chars += int64(len([]rune(q)))
	}
	if docs, ok := payload["documents"].([]any); ok {
		for _, item := range docs {
			switch v := item.(type) {
			case string:
				chars += int64(len([]rune(v)))
			case map[string]any:
				if text, ok := v["text"].(string); ok {
					chars += int64(len([]rune(text)))
				}
			}
		}
	}
	return chars / 4
}
