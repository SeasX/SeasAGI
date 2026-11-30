package auth

import (
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

// 未配置 JWT_SECRET 时 ValidateToken 必须直接报错，而不是用空密钥验签。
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

// GenerateToken 的 tenantID 为可选参数：传入时写入签名 claims。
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

// 显式关闭签名校验流程之外的分支：用空的 JWT_SECRET 生成仍应成功（密钥由上游统一校验）。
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
