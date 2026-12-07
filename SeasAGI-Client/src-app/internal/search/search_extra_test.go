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

// The return value of each provider's Name() method.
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

// Each provider should return an error when no API key is configured.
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

// SetDefault's success and failure (provider not registered) branches.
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

// Search should fall back to the default when maxResults <= 0, without affecting normal calls.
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

// Search should propagate the error upward when the underlying provider returns one.
func TestHandlerSearchProviderError(t *testing.T) {
	handler := NewHandler()
	handler.RegisterProvider(NewMockProvider("mock", nil, errors.New("boom")))

	if _, err := handler.Search(context.Background(), "query", "mock", 5); err == nil {
		t.Error("expected provider error to propagate")
	}
}

// MockProvider should truncate when the number of results exceeds maxResults.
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

// MockProvider should return an error when an error is configured.
func TestMockProviderError(t *testing.T) {
	sentinel := errors.New("mock failure")
	provider := NewMockProvider("mock", nil, sentinel)

	if _, err := provider.Search(context.Background(), "query", 5); !errors.Is(err, sentinel) {
		t.Errorf("expected sentinel error, got %v", err)
	}
}

// ServeHTTP should return 405 for non-GET/POST methods.
func TestServeHTTPMethodNotAllowed(t *testing.T) {
	handler := NewHandler()
	req := httptest.NewRequest(http.MethodDelete, "/?q=test", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ServeHTTP should return 400 when the query term is missing.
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

// ServeHTTP POST uses the query term and parameters from the request body.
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

// ServeHTTP POST should fall back to the URL query when the request body is invalid.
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

// ServeHTTP POST still falls back to the URL query when the body is valid but query is empty.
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

// SearchAll should skip providers that return errors and only aggregate successful results.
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
