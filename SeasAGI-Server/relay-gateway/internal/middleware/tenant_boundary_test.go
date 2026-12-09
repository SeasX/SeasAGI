package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/auth"
)

// Tenant identity can only come from the server-signed token. Historically X-Tenant-Id was used as a fallback,
// allowing any client to impersonate another tenant, write traces, and affect routing (P1-4).
func TestAuthRequiredTenantComesFromSignedTokenOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "tenant-boundary-secret")

	probe := func(token, spoofedTenant string) (int, string) {
		var got string
		r := gin.New()
		r.GET("/probe", AuthRequired(), func(c *gin.Context) {
			got = c.GetString("tenant_id")
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if spoofedTenant != "" {
			req.Header.Set("X-Tenant-Id", spoofedTenant)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, got
	}

	signedToken, err := auth.GenerateToken("user-1", "channel-1", "tenant-a")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if code, got := probe(signedToken, "tenant-evil"); code != http.StatusOK || got != "tenant-a" {
		t.Fatalf("signed tenant overridden by header: code=%d tenant=%q, want 200/tenant-a", code, got)
	}

	// When the token has no tenant_id, fall back to default and never trust the request header.
	legacyToken, err := auth.GenerateToken("user-1", "channel-1")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if code, got := probe(legacyToken, "tenant-evil"); code != http.StatusOK || got != "default" {
		t.Fatalf("header used as fallback: code=%d tenant=%q, want 200/default", code, got)
	}
	if code, got := probe(legacyToken, ""); code != http.StatusOK || got != "default" {
		t.Fatalf("missing tenant claim: code=%d tenant=%q, want 200/default", code, got)
	}
}
