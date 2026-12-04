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

// endpointForPath 把上游路径映射为目录声明的端点名，用于别名能力准入。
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

// requestFeatures 从请求体提取准入所需的最小特征：输入模态与显式参数。
// 只识别会显著影响上游兼容性的参数，避免误伤 temperature 等通用字段。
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
	// 按 JSON 键检测多模态输入；提示词中出现的同名字符串会被转义，不会误判。
	if bytes.Contains(body, []byte(`"image_url"`)) || bytes.Contains(body, []byte(`"input_image"`)) {
		f.InputModalities = append(f.InputModalities, "image")
	}
	if bytes.Contains(body, []byte(`"input_audio"`)) || bytes.Contains(body, []byte(`"audio_url"`)) {
		f.InputModalities = append(f.InputModalities, "audio")
	}
	return f
}

// rejectModelAdmission 把准入失败写成 OpenAI 风格 400，附带字段与允许值。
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

// routeTargetModels 返回请求模型对应的上游候选模型序列；未声明别名时原样返回。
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

// primaryRouteModel 返回显式别名的主目标模型；未声明别名时返回原模型名。
func primaryRouteModel(model string) string {
	if channelStore == nil {
		return model
	}
	if target := channelStore.PrimaryRouteModel(model); target != "" {
		return target
	}
	return model
}

// appendRouteAliases 把可路由的显式别名追加到 /v1/models 列表，
// 让客户端能发现「对外别名」而不是只能看到库存模型名。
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

// rewriteModel 把请求体中的 model 字段替换为上游模型名。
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
