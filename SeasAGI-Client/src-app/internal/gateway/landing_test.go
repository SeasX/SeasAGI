package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthEndpoint(t *testing.T) {
	svc := &Service{listenPort: 4318}
	rec := httptest.NewRecorder()
	svc.handleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("content-type = %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, "http://127.0.0.1:4318") {
		t.Fatalf("unexpected health body: %s", body)
	}
}

func TestRootLandingPage(t *testing.T) {
	svc := &Service{listenPort: 4318}
	rec := httptest.NewRecorder()
	svc.handleRoot(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"SeasAGI 本地网关", "ANTHROPIC_BASE_URL", "/v1/chat/completions", "127.0.0.1:4318"} {
		if !strings.Contains(body, want) {
			t.Fatalf("landing page missing %q", want)
		}
	}
}

func TestUnknownPathStill404(t *testing.T) {
	svc := &Service{listenPort: 4318}
	rec := httptest.NewRecorder()
	svc.handleRoot(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
