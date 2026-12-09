package auth

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// cgo builds register "sqlite3", nocgo builds register "sqlite", matching the fallback in oauth_test.go.
func newTenantBoundaryDB(t *testing.T) *sql.DB {
	t.Helper()
	for _, driver := range []string{"sqlite3", "sqlite"} {
		db, err := sql.Open(driver, ":memory:")
		if err != nil {
			continue
		}
		if _, err := db.Exec(`
			CREATE TABLE users (
				user_id TEXT PRIMARY KEY,
				tenant_id TEXT NOT NULL DEFAULT 'default',
				email TEXT UNIQUE NOT NULL,
				hashed_password TEXT NOT NULL
			);
			INSERT INTO users (user_id, tenant_id, email, hashed_password)
			VALUES ('u-tenant', 'tenant-a', 'tenant@example.com', 'hash');
		`); err == nil {
			return db
		}
		db.Close()
	}
	t.Skip("no sqlite driver available for tests")
	return nil
}

// A server-issued access token must carry the tenant_id from the database,
// otherwise relay-gateway cannot verify tenant identity when it does not share the database.
func TestAccessTokenCarriesSignedTenantID(t *testing.T) {
	t.Setenv("JWT_SECRET", "tenant-boundary-secret")
	db := newTenantBoundaryDB(t)
	defer db.Close()
	prev := database.DB
	database.DB = db
	defer func() { database.DB = prev }()

	tokenStr, err := generateAccessToken("u-tenant", "tenant@example.com")
	if err != nil {
		t.Fatalf("generateAccessToken: %v", err)
	}
	claims, err := validateToken(tokenStr)
	if err != nil {
		t.Fatalf("validateToken: %v", err)
	}
	if claims.TenantID != "tenant-a" {
		t.Fatalf("access token tenant_id = %q, want tenant-a", claims.TenantID)
	}
}

// A forged X-Tenant-Id must not change the tenant identity resolved by the middleware.
// The two paths cover respectively: database available (database is authoritative) and database unavailable (signed claim fallback).
func TestMiddlewareIgnoresSpoofedTenantHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "tenant-boundary-secret")

	cases := []struct {
		name   string
		withDB bool
	}{
		{name: "database wins", withDB: true},
		{name: "signed claim fallback", withDB: false},
	}
	const wantTenant = "tenant-a"

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTenantBoundaryDB(t)
			defer db.Close()
			prev := database.DB

			// Regardless of whether the database is subsequently available, the token is issued by the server while it holds the database.
			database.DB = db
			tokenStr, err := generateAccessToken("u-tenant", "tenant@example.com")
			if err != nil {
				database.DB = prev
				t.Fatalf("generateAccessToken: %v", err)
			}

			if tc.withDB {
				database.DB = db
			} else {
				database.DB = nil
			}
			defer func() { database.DB = prev }()

			var got string
			r := gin.New()
			r.GET("/probe", Middleware(), func(c *gin.Context) {
				got = c.GetString("tenant_id")
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodGet, "/probe", nil)
			req.Header.Set("Authorization", "Bearer "+tokenStr)
			req.Header.Set("X-Tenant-Id", "tenant-evil")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
			}
			if got != wantTenant {
				t.Fatalf("tenant_id = %q, want %q (spoofed header must be ignored)", got, wantTenant)
			}
		})
	}
}
