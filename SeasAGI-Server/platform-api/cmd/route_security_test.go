package cmd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// isPublicWriteRoute reports whether a write route is on the public whitelist:
// login/register/refresh and OAuth endpoints validate parameters or third-party
// signatures in their handlers; all other write routes must pass JWT / ADMIN_SECRET / INTERNAL_API_TOKEN middleware first.
func isPublicWriteRoute(path string) bool {
	switch path {
	case "/api/v1/auth/login", "/api/v1/auth/register", "/api/v1/auth/refresh":
		return true
	case "/healthz":
		return true
	case "/api/v1/admin/session":
		// Public does not mean unauthenticated: the login handler validates ADMIN_SECRET
		// and login rate limiting itself; JWT / Bearer middleware cannot guard it, or the browser would not get the session cookie.
		return true
	}
	return strings.HasPrefix(path, "/api/v1/auth/oauth/") ||
		strings.HasPrefix(path, "/api/v1/version/")
}

func initRouteSecurityDB(t *testing.T) {
	t.Helper()

	database.Close()
	if err := database.Init(filepath.Join(t.TempDir(), "route-security.db")); err != nil {
		t.Fatalf("database.Init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

func setRouteSecurityEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GIN_MODE", "test")
	t.Setenv("SEASAGI_ALLOW_DEV_SECRETS", "1")
	t.Setenv("JWT_SECRET", "route-security-jwt-secret-0123456789")
	t.Setenv("JWT_REFRESH_SECRET", "route-security-refresh-secret-0123456789")
	t.Setenv("ADMIN_SECRET", "route-security-admin-secret")
	t.Setenv("INTERNAL_API_TOKEN", "route-security-internal-token")
}

// concretePath replaces parameter segments in a gin route template with fixed values so a real HTTP request can be issued.
func concretePath(routePath string) string {
	segments := strings.Split(routePath, "/")
	for i, seg := range segments {
		if strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
			segments[i] = "test"
		}
	}
	return strings.Join(segments, "/")
}

// TestRouteSecurityAllWriteEndpoints walks all write routes to ensure unprotected
// endpoints return 401/403 without credentials (/internal may return 503, meaning no key configured so it refuses service).
func TestRouteSecurityAllWriteEndpoints(t *testing.T) {
	initRouteSecurityDB(t)
	setRouteSecurityEnv(t)

	router, err := BuildRouter()
	if err != nil {
		t.Fatalf("BuildRouter failed: %v", err)
	}

	writeRoutes := 0
	for _, route := range router.Routes() {
		switch route.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			continue
		}
		writeRoutes++

		if isPublicWriteRoute(route.Path) {
			continue
		}

		req := httptest.NewRequest(route.Method, concretePath(route.Path), nil)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		status := rec.Code
		if strings.HasPrefix(route.Path, "/api/v1/internal/") {
			if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusServiceUnavailable {
				t.Errorf("unprotected internal route %s %s: got %d, want 401/403/503", route.Method, route.Path, status)
			}
			continue
		}
		if status != http.StatusUnauthorized && status != http.StatusForbidden {
			t.Errorf("unprotected route %s %s: got %d, want 401/403", route.Method, route.Path, status)
		}
	}

	t.Logf("platform-api write routes covered: %d", writeRoutes)
	if writeRoutes == 0 {
		t.Fatal("no write routes discovered; route registration is broken")
	}
}
