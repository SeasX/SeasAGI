package telemetry

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// resetExporterForTest clears sync.Once and the singleton so it can be re-initialized under different configurations.
func resetExporterForTest() {
	once = sync.Once{}
	instance = nil
}

func TestEnabledWithoutEndpoint(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	if Enabled() {
		t.Fatal("未设置 endpoint 时导出器必须处于禁用状态")
	}
	if instance != nil {
		t.Fatal("禁用状态下 instance 必须为 nil")
	}
}

func TestInitExporterParsesConfig(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local:4318/")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0.5")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer token, X-Tenant = acme ,=drop,novalue")
	t.Setenv("OTEL_SERVICE_NAME", "svc-a")

	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}
	if instance.endpoint != "http://collector.local:4318" {
		t.Fatalf("endpoint = %q, 期望去除尾部斜杠", instance.endpoint)
	}
	if instance.sampleRate != 0.5 {
		t.Fatalf("sampleRate = %v, 期望 0.5", instance.sampleRate)
	}
	if instance.service != "svc-a" {
		t.Fatalf("service = %q, 期望 svc-a", instance.service)
	}
	if instance.headers["Content-Type"] != "application/json" {
		t.Fatalf("缺少默认 Content-Type: %+v", instance.headers)
	}
	if instance.headers["Authorization"] != "Bearer token" {
		t.Fatalf("Authorization = %q", instance.headers["Authorization"])
	}
	if instance.headers["X-Tenant"] != "acme" {
		t.Fatalf("X-Tenant = %q, 期望去除首尾空格", instance.headers["X-Tenant"])
	}
	if _, ok := instance.headers[""]; ok {
		t.Fatalf("空 header key 必须被丢弃: %+v", instance.headers)
	}
	if _, ok := instance.headers["novalue"]; ok {
		t.Fatalf("不含 '=' 的 header 必须被丢弃: %+v", instance.headers)
	}
}

func TestInitExporterDefaults(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "")
	t.Setenv("OTEL_SERVICE_NAME", "")

	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}
	if instance.sampleRate != 1 {
		t.Fatalf("sampleRate = %v, 期望默认 1", instance.sampleRate)
	}
	if instance.service != "seasagi-relay-gateway" {
		t.Fatalf("service = %q, 期望默认服务名", instance.service)
	}
	if len(instance.headers) != 1 || instance.headers["Content-Type"] != "application/json" {
		t.Fatalf("headers = %+v, 期望仅含 Content-Type", instance.headers)
	}
}

func TestInitExporterSamplerFallback(t *testing.T) {
	for _, raw := range []string{"abc", "2", "-0.5"} {
		resetExporterForTest()
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", raw)

		if !Enabled() {
			t.Fatalf("sampler=%q: 期望导出器被启用", raw)
		}
		if instance.sampleRate != 1 {
			t.Fatalf("sampler=%q: sampleRate = %v, 期望回退到 1", raw, instance.sampleRate)
		}
	}
}

func TestExportWhenDisabled(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	// While disabled, exporting must return immediately with no side effects.
	Export(Span{TraceID: "trace-disabled"})
}

func TestExportSkipsWhenSampledOut(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}
	// A negative sampling rate guarantees the rand sampling branch hits the skip logic.
	instance.sampleRate = -1
	Export(Span{TraceID: "trace-sampled-out"})
}

func TestExportPostsSpan(t *testing.T) {
	type capture struct {
		path    string
		method  string
		headers http.Header
		body    []byte
	}
	received := make(chan capture, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- capture{path: r.URL.Path, method: r.Method, headers: r.Header.Clone(), body: body}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	t.Setenv("OTEL_SERVICE_NAME", "svc")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "X-Token=abc")
	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}

	Export(Span{
		TraceID:    "trace-post-1",
		SpanID:     "span-post-1",
		Name:       "gateway.request",
		Start:      time.Now().Add(-time.Second),
		End:        time.Now(),
		Attributes: map[string]any{"gen_ai.system": "openai", "code": 200},
	})

	select {
	case c := <-received:
		if c.path != "/v1/traces" {
			t.Fatalf("path = %q, 期望 /v1/traces", c.path)
		}
		if c.method != http.MethodPost {
			t.Fatalf("method = %q, 期望 POST", c.method)
		}
		if c.headers.Get("X-Token") != "abc" {
			t.Fatalf("X-Token = %q", c.headers.Get("X-Token"))
		}
		if c.headers.Get("Content-Type") != "application/json" {
			t.Fatalf("Content-Type = %q", c.headers.Get("Content-Type"))
		}
		if !strings.Contains(string(c.body), "trace-post-1") {
			t.Fatalf("payload 缺少 traceId: %s", c.body)
		}
		var payload map[string]any
		if err := json.Unmarshal(c.body, &payload); err != nil {
			t.Fatalf("payload 不是合法 JSON: %v", err)
		}
		if _, ok := payload["resourceSpans"]; !ok {
			t.Fatalf("payload 缺少 resourceSpans: %+v", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("未收到 OTLP 导出请求")
	}
	// Wait for the background log branch to finish.
	time.Sleep(50 * time.Millisecond)
}

func TestExportRejectedStatus(t *testing.T) {
	handled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		handled <- struct{}{}
	}))
	defer srv.Close()

	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}

	Export(Span{TraceID: "trace-rejected"})

	select {
	case <-handled:
	case <-time.After(3 * time.Second):
		t.Fatal("未收到导出请求")
	}
	time.Sleep(100 * time.Millisecond)
}

type failingTransport struct {
	called chan struct{}
}

func (f *failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	close(f.called)
	return nil, errors.New("dial failed")
}

func TestExportTransportError(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}
	tr := &failingTransport{called: make(chan struct{})}
	instance.client = &http.Client{Transport: tr}

	Export(Span{TraceID: "trace-transport-error"})

	select {
	case <-tr.called:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP 客户端未被调用")
	}
	time.Sleep(50 * time.Millisecond)
}

func TestExportInvalidEndpoint(t *testing.T) {
	resetExporterForTest()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
	if !Enabled() {
		t.Fatal("期望导出器被启用")
	}
	// An invalid URL makes http.NewRequest fail, covering the early-return branch for request construction failures.
	instance.endpoint = "://bad-endpoint"

	Export(Span{TraceID: "trace-invalid-endpoint"})
	time.Sleep(100 * time.Millisecond)
}

func TestBuildPayloadStatusCodes(t *testing.T) {
	statusCodeOf := func(s Span) int {
		payload := buildPayload("svc", s)
		spans := payload["resourceSpans"].([]any)[0].(map[string]any)["scopeSpans"].([]any)[0].(map[string]any)["spans"].([]any)
		return spans[0].(map[string]any)["status"].(map[string]any)["code"].(int)
	}

	span := Span{TraceID: "t", SpanID: "s", Name: "n", Start: time.Now(), End: time.Now()}
	if got := statusCodeOf(span); got != 1 {
		t.Fatalf("非错误 span status code = %d, 期望 1", got)
	}
	span.Error = true
	if got := statusCodeOf(span); got != 2 {
		t.Fatalf("错误 span status code = %d, 期望 2", got)
	}
}

func TestAttrValueTypes(t *testing.T) {
	cases := []struct {
		name string
		in   any
		key  string
		want any
	}{
		{"string", "hello", "stringValue", "hello"},
		{"bool", true, "boolValue", true},
		{"int", 7, "intValue", "7"},
		{"int64", int64(9), "intValue", "9"},
		{"float64", 1.5, "doubleValue", 1.5},
		{"default", []int{1, 2}, "stringValue", "[1 2]"},
	}
	for _, c := range cases {
		got := attrValue(c.in)
		if got[c.key] != c.want {
			t.Fatalf("%s: %s = %v, 期望 %v", c.name, c.key, got[c.key], c.want)
		}
	}
}

func TestIsSensitiveKeyBlank(t *testing.T) {
	for _, k := range []string{"", "   "} {
		if IsSensitiveKey(k) {
			t.Fatalf("空白 key %q 不应被视为敏感", k)
		}
	}
}

func TestErrorTypeForStatusNonError(t *testing.T) {
	for _, code := range []int{0, 200, 399} {
		if got := ErrorTypeForStatus(code); got != "" {
			t.Fatalf("status %d: errorType = %q, 期望空", code, got)
		}
	}
}

func TestGenAIEventFromUsageExplicitTPS(t *testing.T) {
	e := GenAIEventFromUsage(GenAIRequestResult{
		TPS:          12.5,
		OutputTokens: 100,
		StatusCode:   200,
	})
	if e.TPS != 12.5 {
		t.Fatalf("TPS = %v, 期望沿用显式值 12.5", e.TPS)
	}
}
