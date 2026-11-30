package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 各 provider 的 Name() 方法返回值。
func TestProviderNames(t *testing.T) {
	cases := []struct {
		provider SearchProvider
		want     string
	}{
		{NewPerplexityProvider("k"), "perplexity"},
		{NewBraveProvider("k"), "brave"},
		{NewSerperProvider("k"), "serper"},
		{NewExaProvider("k"), "exa"},
		{NewTavilyProvider("k"), "tavily"},
	}
	for _, tc := range cases {
		if got := tc.provider.Name(); got != tc.want {
			t.Errorf("Name() = %q, want %q", got, tc.want)
		}
	}
}

// 未配置 API key 时各 provider 都应返回错误。
func TestProvidersEmptyKeyReturnError(t *testing.T) {
	providers := []SearchProvider{
		NewBraveProvider(""),
		NewSerperProvider(""),
		NewExaProvider(""),
		NewTavilyProvider(""),
	}
	for _, p := range providers {
		if _, err := p.Search(context.Background(), "query", 5); err == nil {
			t.Errorf("%s: expected error for empty API key", p.Name())
		}
	}
}

// SetDefault 成功与失败（provider 未注册）两条分支。
func TestHandlerSetDefault(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("first", []SearchResult{{Title: "1"}}, nil))
	handler.RegisterProvider(NewMockProvider("second", []SearchResult{{Title: "2"}}, nil))

	if err := handler.SetDefault("second"); err != nil {
		t.Fatalf("SetDefault(second): %v", err)
	}
	resp, err := handler.Search(context.Background(), "query", "", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Provider != "second" {
		t.Errorf("expected default provider 'second', got %q", resp.Provider)
	}

	if err := handler.SetDefault("missing"); err == nil {
		t.Error("expected error when setting unregistered provider as default")
	}
}

// maxResults <= 0 时 Search 应回退到默认值，且不影响正常调用。
func TestHandlerSearchDefaultsMaxResults(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", []SearchResult{{Title: "1"}}, nil))

	resp, err := handler.Search(context.Background(), "query", "mock", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.Count != 1 {
		t.Errorf("expected 1 result, got %d", resp.Count)
	}
}

// 底层 provider 返回错误时 Search 应向上传播。
func TestHandlerSearchProviderError(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", nil, errors.New("boom")))

	if _, err := handler.Search(context.Background(), "query", "mock", 5); err == nil {
		t.Error("expected provider error to propagate")
	}
}

// MockProvider 在结果数超过 maxResults 时应截断。
func TestMockProviderTruncates(t *testing.T) {
	results := []SearchResult{{Title: "1"}, {Title: "2"}, {Title: "3"}}
	provider := NewMockProvider("mock", results, nil)

	got, err := provider.Search(context.Background(), "query", 2)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("expected 2 results, got %d", len(got))
	}
}

// MockProvider 配置了错误时应返回错误。
func TestMockProviderError(t *testing.T) {
	sentinel := errors.New("mock failure")
	provider := NewMockProvider("mock", nil, sentinel)

	if _, err := provider.Search(context.Background(), "query", 5); !errors.Is(err, sentinel) {
		t.Errorf("expected sentinel error, got %v", err)
	}
}

// ServeHTTP 非 GET/POST 方法应返回 405。
func TestServeHTTPMethodNotAllowed(t *testing.T) {
	handler := NewHandler()
	req := httptest.NewRequest(http.MethodDelete, "/?q=test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ServeHTTP 缺少查询词时应返回 400。
func TestServeHTTPEmptyQuery(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", nil, nil))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

// ServeHTTP POST 使用请求体中的查询词与参数。
func TestServeHTTPPostBody(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", []SearchResult{{Title: "1"}}, nil))

	body := `{"query":"from body","provider":"mock","max_results":3}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var resp SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Query != "from body" {
		t.Errorf("expected query 'from body', got %q", resp.Query)
	}
}

// ServeHTTP POST 请求体非法时应回退到 URL query。
func TestServeHTTPPostInvalidBodyFallsBackToURL(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", []SearchResult{{Title: "1"}}, nil))

	req := httptest.NewRequest(http.MethodPost, "/?q=from-url&provider=mock", strings.NewReader("not-json"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var resp SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Query != "from-url" {
		t.Errorf("expected fallback query 'from-url', got %q", resp.Query)
	}
}

// ServeHTTP POST 请求体合法但 query 为空时，仍回退到 URL query。
func TestServeHTTPPostEmptyBodyQueryKeepsURLQuery(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", []SearchResult{{Title: "1"}}, nil))

	req := httptest.NewRequest(http.MethodPost, "/?q=url-query&provider=mock", strings.NewReader(`{"max_results":1}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	var resp SearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Query != "url-query" {
		t.Errorf("expected query 'url-query', got %q", resp.Query)
	}
}

// SearchAll 应跳过返回错误的 provider，仅聚合成功结果。
func TestSearchAllSkipsProviderError(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("good", []SearchResult{{Title: "ok", Source: "good"}}, nil))
	handler.RegisterProvider(NewMockProvider("bad", nil, errors.New("boom")))

	resp, err := handler.SearchAll(context.Background(), "query", 5)
	if err != nil {
		t.Fatalf("SearchAll: %v", err)
	}
	if resp.Count != 1 {
		t.Errorf("expected 1 result, got %d", resp.Count)
	}
}
