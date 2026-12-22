package auth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func makeTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc(header) + "." + enc(payload) + ".fakesig"
}

func TestDecodeTokenClaims(t *testing.T) {
	token := makeTestJWT(t, map[string]any{"user_id": "u-123", "email": "a@b.c"})
	claims := decodeTokenClaims(token)
	if claims.UserID != "u-123" || claims.Email != "a@b.c" {
		t.Fatalf("claims = %+v, want u-123 / a@b.c", claims)
	}
	if got := decodeTokenClaims("not-a-jwt"); got != (tokenClaims{}) {
		t.Fatalf("garbage token claims = %+v, want empty", got)
	}
	if got := decodeTokenClaims(""); got != (tokenClaims{}) {
		t.Fatalf("empty token claims = %+v, want empty", got)
	}
}

func TestPersistedAuthStateRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth_state.json")
	old := authStateFilePath
	authStateFilePath = func() string { return path }
	defer func() { authStateFilePath = old }()

	if got := loadPersistedAuthState(); got != (persistedAuthState{}) {
		t.Fatalf("missing file load = %+v, want empty", got)
	}
	savePersistedAuthState(persistedAuthState{Email: "a@b.c", LastLoginAt: "2026-12-20T01:00:00-08:00"})
	got := loadPersistedAuthState()
	if got.Email != "a@b.c" || got.LastLoginAt != "2026-12-20T01:00:00-08:00" {
		t.Fatalf("roundtrip = %+v", got)
	}
	clearPersistedAuthState()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still exists after clear: %v", err)
	}
}

func TestNewServiceRestoresDisplayState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth_state.json")
	oldPath := authStateFilePath
	authStateFilePath = func() string { return path }
	defer func() { authStateFilePath = oldPath }()

	token := makeTestJWT(t, map[string]any{"user_id": "u-9"})
	oldGet := getPlatformToken
	getPlatformToken = func() (string, error) { return token, nil }
	defer func() { getPlatformToken = oldGet }()

	savePersistedAuthState(persistedAuthState{Email: "saved@x.y", LastLoginAt: "2026-12-19T22:00:00-08:00"})
	svc := NewService()
	if !svc.info.IsLoggedIn {
		t.Fatal("expected logged in from keychain token")
	}
	if svc.info.Email == nil || *svc.info.Email != "saved@x.y" {
		t.Fatalf("email = %v, want saved@x.y from persisted state", svc.info.Email)
	}
	if svc.info.LastLoginAt == nil || *svc.info.LastLoginAt != "2026-12-19T22:00:00-08:00" {
		t.Fatalf("last login = %v, want persisted value", svc.info.LastLoginAt)
	}
	if svc.info.UserID == nil || *svc.info.UserID != "u-9" {
		t.Fatalf("user id = %v, want u-9 from claims", svc.info.UserID)
	}
}

func TestNewServiceEmailFromClaimsWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth_state.json")
	oldPath := authStateFilePath
	authStateFilePath = func() string { return path }
	defer func() { authStateFilePath = oldPath }()

	token := makeTestJWT(t, map[string]any{"user_id": "u-1", "email": "claim@x.y"})
	oldGet := getPlatformToken
	getPlatformToken = func() (string, error) { return token, nil }
	defer func() { getPlatformToken = oldGet }()

	savePersistedAuthState(persistedAuthState{Email: "old@x.y", LastLoginAt: "2026-12-19T22:00:00-08:00"})
	svc := NewService()
	if svc.info.Email == nil || *svc.info.Email != "claim@x.y" {
		t.Fatalf("email = %v, want claim@x.y (claims win over persisted)", svc.info.Email)
	}
}
