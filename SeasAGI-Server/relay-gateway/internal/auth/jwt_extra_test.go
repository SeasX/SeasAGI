package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// S5: JWT_TTL_HOURS controls token lifetime; invalid values fall back to 24h.
func TestTokenTTLFromEnv(t *testing.T) {
	t.Setenv("JWT_TTL_HOURS", "48")
	if got := tokenTTL(); got != 48*time.Hour {
		t.Fatalf("tokenTTL = %v, want 48h", got)
	}
	t.Setenv("JWT_TTL_HOURS", "not-a-number")
	if got := tokenTTL(); got != 24*time.Hour {
		t.Fatalf("tokenTTL fallback = %v, want 24h", got)
	}
	t.Setenv("JWT_TTL_HOURS", "")
	if got := tokenTTL(); got != 24*time.Hour {
		t.Fatalf("tokenTTL default = %v, want 24h", got)
	}
}

// ValidateToken must fail outright when JWT_SECRET is unset instead of verifying with an empty key.
func TestValidateTokenRequiresSecret(t *testing.T) {
	token, err := GenerateToken("user-1", "channel-1")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	t.Setenv("JWT_SECRET", "")
	if _, err := ValidateToken(token); err == nil {
		t.Fatal("expected error when JWT_SECRET is not configured")
	}
}

// tenantID is an optional argument to GenerateToken: when provided it is written into the signed claims.
func TestGenerateTokenWithTenant(t *testing.T) {
	t.Setenv("JWT_SECRET", testSecret)

	token, err := GenerateToken("user-1", "channel-1", "tenant-1")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	claims, err := ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if claims.TenantID != "tenant-1" {
		t.Fatalf("TenantID = %q, want %q", claims.TenantID, "tenant-1")
	}
}

// Cover the branches outside the signature verification flow explicitly: generating with an empty JWT_SECRET should still succeed (the key is validated upstream).
func TestGenerateTokenWithEmptySecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "")

	token, err := GenerateToken("user-1", "channel-1", "tenant-1")
	if err != nil {
		t.Fatalf("GenerateToken with empty secret failed: %v", err)
	}

	parsed, err := jwt.ParseWithClaims(token, &Claims{}, func(*jwt.Token) (interface{}, error) {
		return []byte(""), nil
	})
	if err != nil {
		t.Fatalf("parse token signed with empty secret failed: %v", err)
	}
	claims, ok := parsed.Claims.(*Claims)
	if !ok || claims.TenantID != "tenant-1" {
		t.Fatalf("unexpected claims: %+v", parsed.Claims)
	}
}
