package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

type GeminiExecutor struct{}

func (g *GeminiExecutor) Name() string {
	return "gemini"
}

func (g *GeminiExecutor) ChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	// Code Assist / Antigravity subscription channels speak the
	// v1internal envelope instead; see gemini_codeassist_adapter.go.
	if isCloudCodeSubscriptionChannel(config) {
		return cloudCodeChatCompletions(ctx, config, req)
	}

	client := sharedHTTPClient

	geminiBody := protocol.CanonicalToGemini(&protocol.CanonicalRequest{
		Model:    req.Model,
		Messages: req.Messages,
		Stream:   req.Stream,
		Extra:    req.Extra,
	})

	bodyReader, contentType, err := encodeJSONBody(geminiBody)
	if err != nil {
		return nil, err
	}

	apiKey := config.APIKey
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}

	// The key is passed via a request header and must not be appended to the URL (to keep it out of logs/proxy records).
	action := "generateContent"
	query := ""
	if req.Stream {
		action = "streamGenerateContent"
		query = "?alt=sse"
	}
	endpoint := fmt.Sprintf("%s/v1/models/%s:%s%s",
		strings.TrimRight(baseURL, "/"), req.Model, action, query)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	if config.CredentialMode == CredentialModeOAuth {
		// Personal (Google One) subscription accounts authenticate
		// on the standard endpoint with the OAuth access token as a
		// Bearer token; x-goog-api-key is for AI Studio keys only.
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	} else if apiKey != "" {
		httpReq.Header.Set("x-goog-api-key", apiKey)
	}
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}

	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	if req.Stream {
		translatedBody, headers := translateGeminiStream(resp.Body, req.Model)
		return &UpstreamResponse{
			Status:  http.StatusOK,
			Headers: headers,
			Body:    translatedBody,
		}, nil
	}

	translatedBody, headers, err := translateGeminiResponse(resp.Body, req.Model)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	resp.Body.Close()

	return &UpstreamResponse{
		Status:  http.StatusOK,
		Headers: headers,
		Body:    translatedBody,
	}, nil
}

func (g *GeminiExecutor) ListModels(ctx context.Context, config *ProviderConfig) ([]ModelInfo, error) {
	client := metadataHTTPClient

	apiKey := config.APIKey
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/v1/models", strings.TrimRight(baseURL, "/")), nil)
	if err != nil {
		return nil, err
	}
	if config.CredentialMode == CredentialModeOAuth {
		// Mirror the chat path: subscription (Google One) tokens
		// authenticate as Bearer on the standard endpoint; sending
		// the access token in the API-key header is rejected.
		req.Header.Set("Authorization", "Bearer "+apiKey)
	} else if apiKey != "" {
		req.Header.Set("x-goog-api-key", apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	var payload struct {
		Models []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return []ModelInfo{}, nil
	}

	result := make([]ModelInfo, 0, len(payload.Models))
	for _, m := range payload.Models {
		name := strings.TrimPrefix(m.Name, "models/")
		result = append(result, ModelInfo{
			ID:      name,
			Object:  "model",
			Created: time.Now().Unix(),
			OwnedBy: "google",
		})
	}
	return result, nil
}

func (g *GeminiExecutor) GenericPost(ctx context.Context, config *ProviderConfig, path string, body []byte) (*UpstreamResponse, error) {
	return genericPostImpl(ctx, config, path, body, config.APIKey)
}

func translateGeminiResponse(body io.ReadCloser, model string) (io.ReadCloser, http.Header, error) {
	var payload struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string          `json:"name"`
						Args json.RawMessage `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		return nil, nil, err
	}

	var textBuilder strings.Builder
	toolCalls := make([]map[string]any, 0)
	if len(payload.Candidates) > 0 {
		for i, part := range payload.Candidates[0].Content.Parts {
			textBuilder.WriteString(part.Text)
			if part.FunctionCall == nil || part.FunctionCall.Name == "" {
				continue
			}
			args := "{}"
			if len(part.FunctionCall.Args) > 0 && string(part.FunctionCall.Args) != "null" {
				args = string(part.FunctionCall.Args)
			}
			// Gemini does not return a call ID; generate a stable ID from name+index so OpenAI clients can send back tool results.
			toolCalls = append(toolCalls, map[string]any{
				"id":   fmt.Sprintf("call_%s_%d", part.FunctionCall.Name, i),
				"type": "function",
				"function": map[string]any{
					"name":      part.FunctionCall.Name,
					"arguments": args,
				},
			})
		}
	}
	text := textBuilder.String()

	finishReason := "stop"
	if len(payload.Candidates) > 0 {
		finishReason = geminiFinishReason(payload.Candidates[0].FinishReason)
	}
	if len(toolCalls) > 0 && finishReason == "stop" {
		finishReason = "tool_calls"
	}

	message := map[string]any{
		"role":    "assistant",
		"content": text,
	}
	if len(toolCalls) > 0 {
		message["tool_calls"] = toolCalls
	}

	openAIResp := map[string]any{
		"id":      fmt.Sprintf("gemini-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       message,
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]any{
			"prompt_tokens":     payload.UsageMetadata.PromptTokenCount,
			"completion_tokens": payload.UsageMetadata.CandidatesTokenCount,
			"total_tokens":      payload.UsageMetadata.TotalTokenCount,
		},
	}

	data, err := json.Marshal(openAIResp)
	if err != nil {
		return nil, nil, err
	}

	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	return io.NopCloser(strings.NewReader(string(data))), headers, nil
}

// geminiFinishReason maps Gemini finishReason to OpenAI finish_reason.
func geminiFinishReason(reason string) string {
	switch reason {
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT":
		return "content_filter"
	default:
		return "stop"
	}
}

// translateGeminiStream converts Gemini streaming responses (generateContent /
// streamGenerateContent?alt=sse) into OpenAI Chat SSE and accumulates usage; when upstream omits
// usage it estimates locally and marks the result.
func translateGeminiStream(body io.ReadCloser, model string) (io.ReadCloser, http.Header) {
	reader, writer := io.Pipe()
	headers := make(http.Header)
	headers.Set("Content-Type", "text/event-stream")
	headers.Set("Cache-Control", "no-cache")

	go func() {
		defer body.Close()
		defer writer.Close()

		id := fmt.Sprintf("gemini-%d", time.Now().UnixNano())
		created := time.Now().Unix()
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		sentRole := false
		finishReason := "stop"
		toolCallIndex := 0
		inputTokens, outputTokens := 0, 0
		usageSeen := false
		var textBuf strings.Builder

		writeRole := func() {
			if sentRole {
				return
			}
			sentRole = true
			_ = writeSSEChunk(writer, map[string]any{
				"id":      id,
				"object":  "chat.completion.chunk",
				"created": created,
				"model":   model,
				"choices": []map[string]any{
					{"index": 0, "delta": map[string]any{"role": "assistant"}},
				},
			})
		}

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || line == "data: [DONE]" {
				continue
			}
			line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if line == "" || line == "[" || line == "]" {
				continue
			}
			line = strings.TrimSuffix(line, ",")
			var payload struct {
				Candidates []struct {
					Content struct {
						Parts []struct {
							Text         string `json:"text"`
							FunctionCall *struct {
								Name string          `json:"name"`
								Args json.RawMessage `json:"args"`
							} `json:"functionCall"`
						} `json:"parts"`
					} `json:"content"`
					FinishReason string `json:"finishReason"`
				} `json:"candidates"`
				UsageMetadata struct {
					PromptTokenCount     int `json:"promptTokenCount"`
					CandidatesTokenCount int `json:"candidatesTokenCount"`
					TotalTokenCount      int `json:"totalTokenCount"`
				} `json:"usageMetadata"`
			}
			if err := json.Unmarshal([]byte(line), &payload); err != nil {
				continue
			}

			writeRole()

			if payload.UsageMetadata.PromptTokenCount > 0 {
				inputTokens = payload.UsageMetadata.PromptTokenCount
				usageSeen = true
			}
			if payload.UsageMetadata.CandidatesTokenCount > 0 {
				outputTokens = payload.UsageMetadata.CandidatesTokenCount
				usageSeen = true
			}

			if len(payload.Candidates) > 0 {
				if payload.Candidates[0].FinishReason != "" {
					finishReason = geminiFinishReason(payload.Candidates[0].FinishReason)
				}
				var textBuilder strings.Builder
				for i, part := range payload.Candidates[0].Content.Parts {
					textBuilder.WriteString(part.Text)
					if part.FunctionCall == nil || part.FunctionCall.Name == "" {
						continue
					}
					// Gemini stream usually puts the complete functionCall in a single chunk; convert it directly to a tool_calls delta.
					args := "{}"
					if len(part.FunctionCall.Args) > 0 && string(part.FunctionCall.Args) != "null" {
						args = string(part.FunctionCall.Args)
					}
					_ = writeSSEChunk(writer, map[string]any{
						"id":      id,
						"object":  "chat.completion.chunk",
						"created": created,
						"model":   model,
						"choices": []map[string]any{
							{"index": 0, "delta": map[string]any{
								"tool_calls": []map[string]any{
									{
										"index": toolCallIndex,
										"id":    fmt.Sprintf("call_%s_%d", part.FunctionCall.Name, i),
										"type":  "function",
										"function": map[string]any{
											"name":      part.FunctionCall.Name,
											"arguments": args,
										},
									},
								},
							}},
						},
					})
					toolCallIndex++
					if finishReason == "stop" {
						finishReason = "tool_calls"
					}
				}
				if text := textBuilder.String(); text != "" {
					textBuf.WriteString(text)
					_ = writeSSEChunk(writer, map[string]any{
						"id":      id,
						"object":  "chat.completion.chunk",
						"created": created,
						"model":   model,
						"choices": []map[string]any{
							{"index": 0, "delta": map[string]any{"content": text}},
						},
					})
				}
			}
		}

		// Finalize: emit the accumulated usage (estimated locally if missing), then end the stream.
		outTokens := outputTokens
		estimated := false
		if outTokens <= 0 && textBuf.Len() > 0 {
			outTokens = protocol.EstimateTokens(textBuf.String())
			estimated = true
		}
		if !usageSeen && outTokens > 0 {
			estimated = true
		}
		_ = writeSSEChunk(writer, map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{
				{"index": 0, "delta": map[string]any{}, "finish_reason": finishReason},
			},
			"usage": chatUsage(inputTokens, outTokens, estimated),
		})
		_, _ = io.WriteString(writer, "data: [DONE]\n\n")
	}()

	return reader, headers
}
