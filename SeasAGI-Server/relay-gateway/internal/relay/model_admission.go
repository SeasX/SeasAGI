package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/gin-gonic/gin"
)

// endpointForPath maps an upstream path to the endpoint name declared in the catalog, for alias capability admission.
func endpointForPath(path string) string {
	switch {
	case strings.Contains(path, "/chat/completions"):
		return "chat/completions"
	case strings.Contains(path, "/responses"):
		return "responses"
	case strings.Contains(path, "/embeddings"):
		return "embeddings"
	case strings.Contains(path, "/rerank"):
		return "rerank"
	case strings.Contains(path, "/images/"):
		return "images/generations"
	case strings.Contains(path, "/audio/speech"):
		return "audio/speech"
	case strings.Contains(path, "/audio/transcriptions"):
		return "audio/transcriptions"
	case strings.Contains(path, "/messages"):
		return "anthropic"
	case strings.Contains(path, ":generateContent"):
		return "gemini"
	}
	return ""
}

// requestFeatures extracts the minimal admission features from the request body: input modality and explicit parameters.
// Only parameters that significantly affect upstream compatibility are recognized, so generic fields such as temperature are not affected.
func requestFeatures(body []byte) channel.RequestFeatures {
	var f channel.RequestFeatures
	var probe struct {
		Tools           json.RawMessage `json:"tools"`
		ResponseFormat  json.RawMessage `json:"response_format"`
		Reasoning       json.RawMessage `json:"reasoning"`
		ReasoningEffort json.RawMessage `json:"reasoning_effort"`
	}
	if len(body) > 0 && json.Unmarshal(body, &probe) == nil {
		add := func(name string, raw json.RawMessage) {
			switch strings.TrimSpace(string(raw)) {
			case "", "null", "[]", "{}", `""`:
				return
			}
			f.Parameters = append(f.Parameters, name)
		}
		add("tools", probe.Tools)
		add("response_format", probe.ResponseFormat)
		add("reasoning", probe.Reasoning)
		add("reasoning_effort", probe.ReasoningEffort)
	}
	// Multimodal input is detected by JSON key; a same-named string inside the prompt is escaped and cannot be misdetected.
	if bytes.Contains(body, []byte(`"image_url"`)) || bytes.Contains(body, []byte(`"input_image"`)) {
		f.InputModalities = append(f.InputModalities, "image")
	}
	if bytes.Contains(body, []byte(`"input_audio"`)) || bytes.Contains(body, []byte(`"audio_url"`)) {
		f.InputModalities = append(f.InputModalities, "audio")
	}
	return f
}

// rejectModelAdmission writes an admission failure as an OpenAI-style 400 with the field and allowed values.
func rejectModelAdmission(c *gin.Context, err error) {
	payload := gin.H{
		"error": err.Error(),
		"type":  "invalid_request_error",
		"code":  "model_capability_unsupported",
	}
	var ae *channel.AdmissionError
	if errors.As(err, &ae) {
		payload["field"] = ae.Field
		if len(ae.Allowed) > 0 {
			payload["allowed"] = ae.Allowed
		}
	}
	c.JSON(http.StatusBadRequest, payload)
}

// routeTargetModels returns the upstream candidate model sequence for the requested model; undeclared aliases are returned as-is.
func routeTargetModels(model string) []string {
	if channelStore == nil {
		return []string{model}
	}
	targets := channelStore.RouteTargetModels(model)
	if len(targets) == 0 {
		return []string{model}
	}
	return targets
}

// primaryRouteModel returns the primary target model of an explicit alias, or the original model name when the alias is undeclared.
func primaryRouteModel(model string) string {
	if channelStore == nil {
		return model
	}
	if target := channelStore.PrimaryRouteModel(model); target != "" {
		return target
	}
	return model
}

// appendRouteAliases appends routable explicit aliases to the /v1/models list
// so clients can discover the outward aliases instead of only the inventory model names.
func appendRouteAliases(models []map[string]interface{}, seen map[string]bool) []map[string]interface{} {
	if channelStore == nil {
		return models
	}
	for _, route := range channelStore.ListDeclaredRoutes() {
		if route.Alias == "" || seen[route.Alias] {
			continue
		}
		primary := route.PrimaryModel()
		if primary == "" || !seen[primary] {
			continue
		}
		models = append(models, map[string]interface{}{
			"id":                   route.Alias,
			"object":               "model",
			"owned_by":             route.Category,
			"display_name":         route.DisplayName,
			"context_window":       route.ContextWindow,
			"max_output_tokens":    route.MaxOutputTokens,
			"capabilities":         route.Capabilities,
			"input_modalities":     route.InputModalities,
			"output_modalities":    route.OutputModalities,
			"supported_parameters": route.SupportedParameters,
			"endpoints":            route.Endpoints,
			"seasagi_route":        true,
		})
		seen[route.Alias] = true
	}
	return models
}

// rewriteModel replaces the model field in the request body with the upstream model name.
func rewriteModel(body []byte, model string) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	m["model"] = model
	if out, err := json.Marshal(m); err == nil {
		return out
	}
	return body
}
