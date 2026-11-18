// Package telemetry 提供最小 OTLP/HTTP JSON 导出（ENH-7）。
//
// 设计目标：
//   - 默认关闭：未设置 OTEL_EXPORTER_OTLP_ENDPOINT 时所有调用零开销；
//   - 导出失败只写日志，永不阻塞请求；
//   - 只导出单个 gateway.request span，避免引入 OTel SDK 依赖。
package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Span 是一次请求的最小追踪信息。
type Span struct {
	TraceID    string
	SpanID     string
	Name       string
	Start      time.Time
	End        time.Time
	Attributes map[string]any
	Error      bool
}

type exporter struct {
	endpoint   string
	headers    map[string]string
	sampleRate float64
	service    string
	client     *http.Client
}

var (
	once     sync.Once
	instance *exporter
)

func initExporter() {
	endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")), "/")
	if endpoint == "" {
		return
	}
	rate := 1.0
	if raw := strings.TrimSpace(os.Getenv("OTEL_TRACES_SAMPLER_ARG")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && v <= 1 {
			rate = v
		}
	}
	headers := map[string]string{"Content-Type": "application/json"}
	for _, pair := range strings.Split(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"), ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && k != "" {
			headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	service := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME"))
	if service == "" {
		service = "seasagi-relay-gateway"
	}
	instance = &exporter{
		endpoint:   endpoint,
		headers:    headers,
		sampleRate: rate,
		service:    service,
		client:     &http.Client{Timeout: 2 * time.Second},
	}
}

// Enabled 报告 OTLP 导出是否启用。
func Enabled() bool {
	once.Do(initExporter)
	return instance != nil
}

// Export 异步导出一个 span；未启用时直接返回。
func Export(span Span) {
	if !Enabled() {
		return
	}
	if instance.sampleRate < 1 && rand.Float64() > instance.sampleRate {
		return
	}
	payload := buildPayload(instance.service, span)
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	go func() {
		req, err := http.NewRequest(http.MethodPost, instance.endpoint+"/v1/traces", bytes.NewReader(body))
		if err != nil {
			return
		}
		for k, v := range instance.headers {
			req.Header.Set(k, v)
		}
		resp, err := instance.client.Do(req)
		if err != nil {
			log.Printf("otlp export failed: %v", err)
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 {
			log.Printf("otlp export rejected: HTTP %d", resp.StatusCode)
		}
	}()
}

func buildPayload(service string, span Span) map[string]any {
	attrs := make([]map[string]any, 0, len(span.Attributes))
	for k, v := range span.Attributes {
		attrs = append(attrs, map[string]any{"key": k, "value": attrValue(v)})
	}
	status := map[string]any{"code": 1}
	if span.Error {
		status["code"] = 2
	}
	out := map[string]any{
		"traceId":           span.TraceID,
		"spanId":            span.SpanID,
		"name":              span.Name,
		"kind":              2,
		"startTimeUnixNano": strconv.FormatInt(span.Start.UnixNano(), 10),
		"endTimeUnixNano":   strconv.FormatInt(span.End.UnixNano(), 10),
		"attributes":        attrs,
		"status":            status,
	}
	return map[string]any{
		"resourceSpans": []any{map[string]any{
			"resource": map[string]any{"attributes": []any{
				map[string]any{"key": "service.name", "value": map[string]any{"stringValue": service}},
			}},
			"scopeSpans": []any{map[string]any{
				"scope": map[string]any{"name": "seasagi.relay"},
				"spans": []any{out},
			}},
		}},
	}
}

func attrValue(v any) map[string]any {
	switch val := v.(type) {
	case string:
		return map[string]any{"stringValue": val}
	case bool:
		return map[string]any{"boolValue": val}
	case int:
		return map[string]any{"intValue": strconv.FormatInt(int64(val), 10)}
	case int64:
		return map[string]any{"intValue": strconv.FormatInt(val, 10)}
	case float64:
		return map[string]any{"doubleValue": val}
	default:
		return map[string]any{"stringValue": fmt.Sprint(val)}
	}
}
