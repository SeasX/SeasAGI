package relay

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/hooks"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/telemetry"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/timeutil"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/trace"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/usage"
	"github.com/gin-gonic/gin"
)

// Request body limits: regular JSON 32MB, multipart (audio/file) 64MB, in-memory buffer 16MB with the rest spilled to disk.
// Variables are used for test overrides; they should not be modified in production.
var (
	maxJSONBodyBytes       int64 = 32 << 20
	maxMultipartBodyBytes  int64 = 64 << 20
	maxMultipartMemorySize int64 = 16 << 20
)

// upstreamClient reuses a connection pool; it only limits the response header wait time and sets no overall timeout covering the whole body,
// preventing long answers/streaming responses from being truncated at 120s.
var upstreamClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 120 * time.Second
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	return &http.Client{Transport: transport}
}()

type ChatRequest struct {
	Model    string                   `json:"model"`
	Messages []map[string]interface{} `json:"messages"`
	Stream   bool                     `json:"stream"`
}

var channelStore *channel.Store

func SetChannelStore(s *channel.Store) {
	channelStore = s
}

// recordTrace records tracing and usage for one request: the local trace is persisted, OTLP is exported as a side channel,
// and usage is reported to the control plane asynchronously (a side-channel failure does not affect the forwarded result).
// When capability is empty the platform treats the request as chat.
func recordTrace(traceID, tenantID, userID, deviceID, channelID, model, method, path string, statusCode, latencyMs int, clientIP, capability string) {
	if s := trace.GetStore(); s != nil {
		s.Insert(trace.Record{
			TraceID:    traceID,
			UserID:     userID,
			DeviceID:   deviceID,
			TenantID:   tenantID,
			ChannelID:  channelID,
			Model:      model,
			Method:     method,
			Path:       path,
			StatusCode: statusCode,
			LatencyMs:  latencyMs,
			ClientIP:   clientIP,
			CreatedAt:  timeutil.NowSQLite(),
		})
	}
	// The community edition does not parse the upstream response body, so token counts stay 0; request counts, models, and status codes remain accurate.
	usage.ReportAsync(usage.Event{
		RequestID:  traceID,
		UserID:     userID,
		DeviceID:   deviceID,
		ChannelID:  channelID,
		Model:      model,
		Capability: capability,
		LatencyMs:  latencyMs,
		StatusCode: statusCode,
	})
	// ENH-7: OTLP side-channel export; the community edition does not parse upstream usage, so token/cost are left empty.
	end := time.Now()
	attrs := map[string]any{
		"gen_ai.system":        "seasagi",
		"gen_ai.request.model": model,
		"seasagi.channel_id":   channelID,
		"seasagi.tenant_hash":  shortHash(tenantID),
		"seasagi.user_hash":    shortHash(userID),
		"http.status_code":     statusCode,
	}
	// MAG-6: merge gen_ai semantic attributes derived from the request outcome.
	for k, v := range telemetry.BuildGenAIAttributes(telemetry.GenAIEventFromUsage(telemetry.GenAIRequestResult{
		Provider:     "seasagi",
		RequestModel: model,
		LatencyMs:    int64(latencyMs),
		StatusCode:   statusCode,
	})) {
		attrs[k] = v
	}
	telemetry.Export(telemetry.Span{
		TraceID:    traceID,
		SpanID:     newSpanID(),
		Name:       "gateway.request",
		Start:      end.Add(-time.Duration(latencyMs) * time.Millisecond),
		End:        end,
		Error:      statusCode >= 400,
		Attributes: attrs,
	})
}

func shortHash(v string) string {
	if v == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:8])
}

func newSpanID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// readJSONBody reads the JSON request body and enforces a size limit; on failure the response is already written, so the caller should return directly.
func readJSONBody(c *gin.Context) ([]byte, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(c, http.StatusRequestEntityTooLarge, "request_too_large", "request body too large", nil)
			return nil, false
		}
		WriteError(c, http.StatusBadRequest, "invalid_request_body", "failed to read request body", nil)
		return nil, false
	}
	return body, true
}

// readMultipartForm enforces the multipart size limit and parses the form; on failure the response is already written.
func readMultipartForm(c *gin.Context) (*multipart.Form, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxMultipartBodyBytes)
	if err := c.Request.ParseMultipartForm(maxMultipartMemorySize); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(c, http.StatusRequestEntityTooLarge, "request_too_large", "request body too large", nil)
			return nil, false
		}
		WriteError(c, http.StatusBadRequest, "invalid_multipart_form", "invalid multipart form", nil)
		return nil, false
	}
	return c.Request.MultipartForm, true
}

// copyStream forwards the upstream response frame by frame with per-frame flush, avoiding buffering that delays the first token in streaming responses.
func copyStream(c *gin.Context, src io.Reader) {
	flusher, _ := c.Writer.(http.Flusher)
	buf := make([]byte, 4096)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, writeErr := c.Writer.Write(buf[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}

func ChatCompletions(c *gin.Context) {
	bodyBytes, ok := readJSONBody(c)
	if !ok {
		return
	}
	var req ChatRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		WriteError(c, http.StatusBadRequest, "invalid_request_body", "invalid request body", nil)
		return
	}
	c.Set("request_model", req.Model)

	// P2-2: alias capabilities declared in the catalog take part in admission; undeclared models keep their previous behavior.
	if channelStore != nil {
		if err := channelStore.CheckModelAdmission(req.Model, endpointForPath("/v1/chat/completions"), requestFeatures(bodyBytes)); err != nil {
			rejectModelAdmission(c, err)
			return
		}
	}

	channelID := c.GetString("channel_id")
	userID := c.GetString("user_id")
	deviceID := c.GetString("device_id")
	tenantID := c.GetString("tenant_id")
	traceID := c.GetString("trace_id")

	var upstreamURL, apiKey string
	// An outward alias is first mapped to the primary target inventory model, then a route is chosen among the target candidates.
	upstreamModel := primaryRouteModel(req.Model)

	if channelStore != nil {
		if ch, ok := channelStore.GetChannel(channelID); ok && ch.Enabled && !ch.ReadOnly {
			upstreamURL = strings.TrimRight(ch.BaseURL, "/") + "/v1/chat/completions"
			apiKey = ch.APIKey
		} else {
			for _, targetModel := range routeTargetModels(req.Model) {
				ch, resolvedModel := channelStore.ResolveChannel(targetModel)
				if ch == nil {
					continue
				}
				upstreamURL = strings.TrimRight(ch.BaseURL, "/") + "/v1/chat/completions"
				apiKey = ch.APIKey
				upstreamModel = resolvedModel
				channelID = ch.ChannelID
				c.Set("channel_id", channelID)
				break
			}
		}
	}

	if upstreamURL == "" {
		WriteError(c, http.StatusBadRequest, "no_available_channel", "no available upstream channel for model: "+req.Model, nil)
		return
	}

	if upstreamModel != req.Model {
		var bodyMap map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &bodyMap); err == nil {
			bodyMap["model"] = upstreamModel
			if newBody, err := json.Marshal(bodyMap); err == nil {
				bodyBytes = newBody
			}
		}
	}

	// P2-1: run the privacy/cache/route/transform stages before forwarding (master switch off by default).
	runRequestStages(c.Request.Context(), hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: channelID, Model: req.Model, UpstreamModel: upstreamModel,
		Capability: "chat", Method: "POST", Path: "/v1/chat/completions", ClientIP: c.ClientIP(), CacheStatus: "bypass",
	})

	start := time.Now()

	upstreamReq, _ := http.NewRequest("POST", upstreamURL, bytes.NewReader(bodyBytes))
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("X-Trace-Id", traceID)
	if apiKey != "" {
		upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if req.Stream {
		upstreamReq.Header.Set("Accept", "text/event-stream")
	}

	client := upstreamClient
	resp, err := client.Do(upstreamReq)
	if err != nil {
		if channelStore != nil {
			channelStore.UpdateHealth(channelID, channel.HealthStatus{
				Healthy:    false,
				Error:      err.Error(),
				ConsecFail: 1,
			})
		}
		WriteError(c, http.StatusBadGateway, "upstream_request_failed", "upstream request failed", nil)
		return
	}
	defer resp.Body.Close()

	duration := time.Since(start)
	if channelStore != nil {
		switch {
		case resp.StatusCode >= 500:
			updateChannelHealth(channelID, false, resp.StatusCode, "")
		case resp.StatusCode >= 200 && resp.StatusCode < 400:
			updateChannelHealth(channelID, true, resp.StatusCode, "")
		}
		// 4xx is a request-side problem (including 429 rate limiting and 401 credential errors) and does not count toward consecutive channel failures, avoiding a false "channel unavailable" verdict.
	}

	// ENH-10: do not commit an empty stream. If the upstream returned 200 and closed before
	// writing any event, surface a retryable 502 so the caller can fall back.
	bodyReader := io.Reader(resp.Body)
	var streamPrefix []byte
	if req.Stream && resp.StatusCode == http.StatusOK {
		prefix, reader, probeErr := peekStreamFirstChunk(resp.Body)
		if probeErr != nil {
			if channelStore != nil {
				consecFail := 1
				if ch, _ := channelStore.GetChannel(channelID); ch != nil {
					consecFail = ch.Health.ConsecFail + 1
				}
				channelStore.UpdateHealth(channelID, channel.HealthStatus{
					Healthy:    false,
					StatusCode: http.StatusBadGateway,
					ConsecFail: consecFail,
				})
			}
			dispatchTrace(hooks.Data{
				RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
				ChannelID: channelID, Model: req.Model, Capability: "chat", Method: "POST",
				Path: "/v1/chat/completions", ClientIP: c.ClientIP(),
				StatusCode: http.StatusBadGateway, LatencyMs: int(duration.Milliseconds()),
			})
			WriteError(c, http.StatusBadGateway, "upstream_stream_incomplete", "upstream stream ended before first content", map[string]any{"trace_id": traceID})
			return
		}
		streamPrefix, bodyReader = prefix, reader
	}

	dispatchTrace(hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: channelID, Model: req.Model, Capability: "chat", Method: "POST",
		Path: "/v1/chat/completions", ClientIP: c.ClientIP(),
		StatusCode: resp.StatusCode, LatencyMs: int(duration.Milliseconds()),
	})

	copyUpstreamHeaders(c.Writer.Header(), resp.Header)
	c.Writer.WriteHeader(resp.StatusCode)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	if len(streamPrefix) > 0 {
		if _, err := c.Writer.Write(streamPrefix); err != nil {
			return
		}
		if flusher, ok := c.Writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}
	copyStream(c, bodyReader)
}

func ListModels(c *gin.Context) {
	channelID := c.GetString("channel_id")

	if channelStore != nil {
		if ch, ok := channelStore.GetChannel(channelID); ok && ch.Enabled {
			models := make([]map[string]interface{}, 0, len(ch.Models))
			seen := make(map[string]bool, len(ch.Models))
			for _, m := range ch.Models {
				entry := map[string]interface{}{
					"id":       m,
					"object":   "model",
					"owned_by": ch.ProviderType,
				}
				if meta := channelStore.GetModelMetadata(m); meta != nil {
					for k, v := range meta {
						entry[k] = v
					}
				}
				models = append(models, entry)
				seen[m] = true
			}
			c.JSON(http.StatusOK, gin.H{"object": "list", "data": appendRouteAliases(models, seen)})
			return
		}

		allModels := make([]map[string]interface{}, 0)
		seen := make(map[string]bool)
		for _, ch := range channelStore.ListEnabledChannels() {
			for _, m := range ch.Models {
				if !seen[m] {
					seen[m] = true
					entry := map[string]interface{}{
						"id":       m,
						"object":   "model",
						"owned_by": ch.ProviderType,
					}
					if meta := channelStore.GetModelMetadata(m); meta != nil {
						for k, v := range meta {
							entry[k] = v
						}
					}
					allModels = append(allModels, entry)
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"object": "list", "data": appendRouteAliases(allModels, seen)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"object": "list", "data": []interface{}{}})
	_ = channelID
}

func Embeddings(c *gin.Context) {
	relayJSON(c, "/v1/embeddings", "embeddings")
}

// Rerank forwards rerank requests (ENH-8 T1).
func Rerank(c *gin.Context) {
	relayJSON(c, "/v1/rerank", "rerank")
}

func CreateImage(c *gin.Context) {
	relayJSON(c, "/v1/images/generations", "image")
}

func CreateSpeech(c *gin.Context) {
	relayJSON(c, "/v1/audio/speech", "tts")
}

func CreateTranscription(c *gin.Context) {
	relayMultipart(c, "/v1/audio/transcriptions", "stt")
}

// Messages proxies Anthropic Messages API requests (`/v1/messages`).
// The upstream channel must speak the Anthropic protocol; auth is forwarded as `x-api-key`,
// which is what Anthropic SDK / Claude Code send (S3).
func Messages(c *gin.Context) {
	relayJSONWithAuth(c, "/v1/messages", "chat", true)
}

func relayJSON(c *gin.Context, upstreamPath, capability string) {
	relayJSONWithAuth(c, upstreamPath, capability, false)
}

// relayJSONWithAuth forwards a JSON request upstream. When xAPIKey is true the upstream credential is
// sent via `x-api-key` (Anthropic style) instead of `Authorization: Bearer` (OpenAI style).
func relayJSONWithAuth(c *gin.Context, upstreamPath, capability string, xAPIKey bool) {
	bodyBytes, ok := readJSONBody(c)
	if !ok {
		return
	}

	var req struct {
		Model string `json:"model"`
	}
	json.Unmarshal(bodyBytes, &req)
	c.Set("request_model", req.Model)

	// P2-2: non-Chat endpoints also enforce alias capability admission.
	if channelStore != nil {
		if err := channelStore.CheckModelAdmission(req.Model, endpointForPath(upstreamPath), requestFeatures(bodyBytes)); err != nil {
			rejectModelAdmission(c, err)
			return
		}
	}
	// The outward alias is mapped to the primary target inventory model before the upstream is chosen.
	upstreamModel := primaryRouteModel(req.Model)

	channelID := c.GetString("channel_id")
	userID := c.GetString("user_id")
	deviceID := c.GetString("device_id")
	tenantID := c.GetString("tenant_id")
	traceID := c.GetString("trace_id")

	upstreamURL, apiKey, resolvedModel, resolvedChannelID := resolveUpstream(channelID, upstreamModel, upstreamPath)
	if upstreamURL == "" {
		WriteError(c, http.StatusBadRequest, "unsupported_endpoint", fmt.Sprintf("no available upstream channel for model: %s", req.Model), nil)
		return
	}
	c.Set("channel_id", resolvedChannelID)

	// P2-1: run the read-only stages before forwarding (master switch off by default).
	runRequestStages(c.Request.Context(), hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: resolvedChannelID, Model: req.Model, UpstreamModel: resolvedModel,
		Capability: capability, Method: "POST", Path: upstreamPath, ClientIP: c.ClientIP(), CacheStatus: "bypass",
	})

	if resolvedModel != req.Model {
		var bodyMap map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &bodyMap); err == nil {
			bodyMap["model"] = resolvedModel
			if newBody, err := json.Marshal(bodyMap); err == nil {
				bodyBytes = newBody
			}
		}
	}

	start := time.Now()
	upstreamReq, _ := http.NewRequest("POST", upstreamURL, bytes.NewReader(bodyBytes))
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("X-Trace-Id", traceID)
	if xAPIKey {
		if apiKey != "" {
			upstreamReq.Header.Set("x-api-key", apiKey)
		}
		if version := strings.TrimSpace(c.GetHeader("anthropic-version")); version != "" {
			upstreamReq.Header.Set("anthropic-version", version)
		}
	} else if apiKey != "" {
		upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := upstreamClient
	resp, err := client.Do(upstreamReq)
	if err != nil {
		updateChannelHealth(resolvedChannelID, false, 0, err.Error())
		WriteError(c, http.StatusBadGateway, "upstream_request_failed", "upstream request failed", nil)
		return
	}
	defer resp.Body.Close()

	duration := time.Since(start)
	healthy := resp.StatusCode >= 200 && resp.StatusCode < 400
	updateChannelHealthAfterRequest(resolvedChannelID, healthy, resp.StatusCode)

	dispatchTrace(hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: resolvedChannelID, Model: req.Model, Capability: capability, Method: "POST",
		Path: upstreamPath, ClientIP: c.ClientIP(), StatusCode: resp.StatusCode, LatencyMs: int(duration.Milliseconds()),
	})

	copyUpstreamHeaders(c.Writer.Header(), resp.Header)
	c.Writer.WriteHeader(resp.StatusCode)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	copyStream(c, resp.Body)
}

func relayMultipart(c *gin.Context, upstreamPath, capability string) {
	form, ok := readMultipartForm(c)
	if !ok {
		return
	}

	channelID := c.GetString("channel_id")
	userID := c.GetString("user_id")
	deviceID := c.GetString("device_id")
	tenantID := c.GetString("tenant_id")
	traceID := c.GetString("trace_id")
	model := c.PostForm("model")
	c.Set("request_model", model)

	// P2-2: alias capability admission on the multipart path (STT is treated as audio input).
	if channelStore != nil {
		features := channel.RequestFeatures{}
		if capability == "stt" {
			features.InputModalities = []string{"audio"}
		}
		if err := channelStore.CheckModelAdmission(model, endpointForPath(upstreamPath), features); err != nil {
			rejectModelAdmission(c, err)
			return
		}
	}
	upstreamModel := primaryRouteModel(model)

	upstreamURL, apiKey, resolvedModel, resolvedChannelID := resolveUpstream(channelID, upstreamModel, upstreamPath)
	if upstreamURL == "" {
		WriteError(c, http.StatusBadRequest, "unsupported_endpoint", fmt.Sprintf("no available upstream channel for model: %s", model), nil)
		return
	}
	c.Set("channel_id", resolvedChannelID)

	// P2-1: the multipart path runs the read-only stages before forwarding (master switch off by default).
	runRequestStages(c.Request.Context(), hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: resolvedChannelID, Model: model, UpstreamModel: resolvedModel,
		Capability: capability, Method: "POST", Path: upstreamPath, ClientIP: c.ClientIP(), CacheStatus: "bypass",
	})

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	for fieldName, files := range form.File {
		for _, file := range files {
			part, err := writer.CreateFormFile(fieldName, file.Filename)
			if err != nil {
				continue
			}
			src, err := file.Open()
			if err != nil {
				continue
			}
			_, _ = io.Copy(part, src)
			src.Close()
		}
	}

	for fieldName, values := range form.Value {
		for _, value := range values {
			if fieldName == "model" && resolvedModel != model {
				_ = writer.WriteField(fieldName, resolvedModel)
			} else {
				_ = writer.WriteField(fieldName, value)
			}
		}
	}
	writer.Close()

	start := time.Now()
	upstreamReq, _ := http.NewRequest("POST", upstreamURL, bytes.NewReader(buf.Bytes()))
	upstreamReq.Header.Set("Content-Type", writer.FormDataContentType())
	upstreamReq.Header.Set("X-Trace-Id", traceID)
	if apiKey != "" {
		upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := upstreamClient
	resp, err := client.Do(upstreamReq)
	if err != nil {
		updateChannelHealth(resolvedChannelID, false, 0, err.Error())
		WriteError(c, http.StatusBadGateway, "upstream_request_failed", "upstream request failed", nil)
		return
	}
	defer resp.Body.Close()

	duration := time.Since(start)
	healthy := resp.StatusCode >= 200 && resp.StatusCode < 400
	updateChannelHealthAfterRequest(resolvedChannelID, healthy, resp.StatusCode)

	dispatchTrace(hooks.Data{
		RequestID: traceID, TraceID: traceID, TenantID: tenantID, UserID: userID, DeviceID: deviceID,
		ChannelID: resolvedChannelID, Model: model, Capability: capability, Method: "POST",
		Path: upstreamPath, ClientIP: c.ClientIP(), StatusCode: resp.StatusCode, LatencyMs: int(duration.Milliseconds()),
	})

	copyUpstreamHeaders(c.Writer.Header(), resp.Header)
	c.Writer.WriteHeader(resp.StatusCode)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	copyStream(c, resp.Body)
}

func resolveUpstream(channelID, model, upstreamPath string) (string, string, string, string) {
	if channelStore == nil {
		return "", "", "", ""
	}

	if ch, ok := channelStore.GetChannel(channelID); ok && ch.Enabled && !ch.ReadOnly {
		return strings.TrimRight(ch.BaseURL, "/") + upstreamPath, ch.APIKey, model, channelID
	}
	if ch, resolvedModel := channelStore.ResolveChannel(model); ch != nil {
		return strings.TrimRight(ch.BaseURL, "/") + upstreamPath, ch.APIKey, resolvedModel, ch.ChannelID
	}
	return "", "", "", ""
}

func updateChannelHealth(channelID string, healthy bool, statusCode int, errMsg string) {
	if channelStore == nil {
		return
	}
	consecFail := 0
	if !healthy {
		consecFail = 1
		if ch, ok := channelStore.GetChannel(channelID); ok {
			consecFail = ch.Health.ConsecFail + 1
		}
	}
	channelStore.UpdateHealth(channelID, channel.HealthStatus{
		Healthy:    healthy,
		StatusCode: statusCode,
		Error:      errMsg,
		ConsecFail: consecFail,
	})
}

func updateChannelHealthAfterRequest(channelID string, healthy bool, statusCode int) {
	if channelStore == nil {
		return
	}
	// 4xx is a request-side problem (rate limiting, auth, bad parameters) and must not pollute channel health counters; only 5xx/success change state.
	if statusCode >= 400 && statusCode < 500 {
		return
	}
	ch, _ := channelStore.GetChannel(channelID)
	consecFail := 0
	if !healthy {
		consecFail = 1
		if ch != nil {
			consecFail = ch.Health.ConsecFail + 1
		}
	}
	channelStore.UpdateHealth(channelID, channel.HealthStatus{
		Healthy:    healthy,
		StatusCode: statusCode,
		ConsecFail: consecFail,
	})
}
