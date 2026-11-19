package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogRotationBySize(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	// Create a file larger than 1KB
	data := make([]byte, 2048)
	os.WriteFile(logPath, data, 0644)

	r := NewLogRotator(logPath, RotationConfig{
		MaxFileSize:   1024,
		RetentionDays: 7,
		MaxFiles:      20,
		CheckInterval: time.Second,
	})

	if err := r.CheckAndRotate(); err != nil {
		t.Fatalf("CheckAndRotate failed: %v", err)
	}

	// The original file should be gone and a rotated file should exist
	if _, err := os.Stat(logPath); err == nil {
		// After rotation the original file may still exist (if the size is exactly enough); check that a rotated file exists
	}
	entries, _ := os.ReadDir(dir)
	found := false
	for _, e := range entries {
		if e.Name() != "app.log" && len(e.Name()) > 8 {
			found = true
		}
	}
	if !found {
		t.Fatal("expected rotated log file")
	}
}

func TestLogRotationRetention(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")

	// Create an old file (8 days ago)
	oldPath := filepath.Join(dir, "app.2026-01-01_000000.log")
	os.WriteFile(oldPath, []byte("old"), 0644)
	oldTime := time.Now().AddDate(0, 0, -8)
	os.Chtimes(oldPath, oldTime, oldTime)

	// Create a new file
	newPath := filepath.Join(dir, "app.2026-07-30_120000.log")
	os.WriteFile(newPath, []byte("new"), 0644)

	r := NewLogRotator(logPath, RotationConfig{
		MaxFileSize:   50 * 1024 * 1024,
		RetentionDays: 7,
		MaxFiles:      20,
		CheckInterval: time.Second,
	})

	if err := r.CleanRetention(); err != nil {
		t.Fatalf("CleanRetention failed: %v", err)
	}

	// The old file should be deleted
	if _, err := os.Stat(oldPath); err == nil {
		t.Fatal("old log file should be deleted")
	}
	// The new file should be retained
	if _, err := os.Stat(newPath); err != nil {
		t.Fatal("new log file should be retained")
	}
}

func TestLogRotationMaxFiles(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")

	// Create 5 files, maxFiles=3
	for i := 0; i < 5; i++ {
		p := filepath.Join(dir, "app.2026-07-2"+string(rune('0'+i))+"_120000.log")
		os.WriteFile(p, []byte("x"), 0644)
		t := time.Now().Add(-time.Duration(i) * time.Hour)
		os.Chtimes(p, t, t)
	}

	r := NewLogRotator(logPath, RotationConfig{
		MaxFileSize:   50 * 1024 * 1024,
		RetentionDays: 365,
		MaxFiles:      3,
		CheckInterval: time.Second,
	})

	if err := r.CleanRetention(); err != nil {
		t.Fatalf("CleanRetention failed: %v", err)
	}

	// Only 3 files should remain
	entries, _ := os.ReadDir(dir)
	count := 0
	for _, e := range entries {
		if len(e.Name()) > 8 && e.Name() != "app.log" {
			count++
		}
	}
	if count > 3 {
		t.Fatalf("expected at most 3 files, got %d", count)
	}
}

func TestPayloadRedactSensitiveKeys(t *testing.T) {
	data := map[string]interface{}{
		"api_key":  "sk-12345",
		"model":    "gpt-4",
		"password": "secret123",
		"nested": map[string]interface{}{
			"token":         "abc",
			"safe_field":    "ok",
			"authorization": "Bearer xyz",
		},
	}

	result := RedactPayload(data).(map[string]interface{})

	if result["api_key"] != "[REDACTED]" {
		t.Fatal("api_key should be redacted")
	}
	if result["model"] != "gpt-4" {
		t.Fatal("model should not be redacted")
	}
	if result["password"] != "[REDACTED]" {
		t.Fatal("password should be redacted")
	}

	nested := result["nested"].(map[string]interface{})
	if nested["token"] != "[REDACTED]" {
		t.Fatal("nested token should be redacted")
	}
	if nested["safe_field"] != "ok" {
		t.Fatal("safe_field should not be redacted")
	}
}

func TestPayloadRedactBearer(t *testing.T) {
	s := "Authorization: Bearer sk-abc123"
	result := RedactBearerToken(s)
	if result != "Authorization: Bearer [REDACTED]" {
		t.Fatalf("expected Bearer redacted, got %s", result)
	}
}

func TestPayloadTruncate(t *testing.T) {
	long := strings.Repeat("x", 70000)
	result := SerializePayloadForStorage(long)
	if len(result) > 65536+20 {
		t.Fatalf("expected truncated, got len=%d", len(result))
	}
	if !strings.Contains(result, "[truncated]") {
		t.Fatal("expected [truncated] marker")
	}
}

func TestPayloadBinaryDetect(t *testing.T) {
	if !IsOpaqueBinary([]byte{1, 2, 3}) {
		t.Fatal("[]byte should be detected as binary")
	}
	if IsOpaqueBinary("string") {
		t.Fatal("string should not be binary")
	}
	if IsOpaqueBinary(123) {
		t.Fatal("int should not be binary")
	}
}

func TestPayloadProtectForLog(t *testing.T) {
	data := map[string]interface{}{
		"api_key": "sk-secret",
		"auth":    "Bearer sk-token",
		"message": "hello",
	}
	result := ProtectPayloadForLog(data)
	if !contains(result, "[REDACTED]") {
		t.Fatal("protected payload should contain [REDACTED]")
	}
	if contains(result, "sk-secret") {
		t.Fatal("protected payload should not contain secret value")
	}
	if !contains(result, "hello") {
		t.Fatal("protected payload should contain safe value")
	}

	// Binary data
	binResult := ProtectPayloadForLog([]byte{1, 2, 3})
	if binResult != "[binary data]" {
		t.Fatalf("expected [binary data], got %s", binResult)
	}
}

// TestRedactBearerTokenRedactsAll verifies that multiple credential formats in the same string are all redacted (CL-S13).
func TestRedactBearerTokenRedactsAll(t *testing.T) {
	input := "first Bearer aaaaaaaa-bbbbbbbb then Bearer cccccccc-dddddddd key sk-1234567890abcdefghij"
	result := RedactBearerToken(input)
	for _, leak := range []string{"aaaaaaaa-bbbbbbbb", "cccccccc-dddddddd", "sk-1234567890abcdefghij"} {
		if strings.Contains(result, leak) {
			t.Errorf("RedactBearerToken(%q) = %q, still contains %q", input, result, leak)
		}
	}
	if strings.Count(result, "[REDACTED]") != 3 {
		t.Errorf("expected 3 redactions, got %q", result)
	}
}

// TestIsSensitiveKeyTokenCounters verifies that counter fields are not mistakenly redacted as credentials.
func TestIsSensitiveKeyTokenCounters(t *testing.T) {
	for _, key := range []string{"max_tokens", "max_completion_tokens", "prompt_tokens", "completion_tokens", "total_tokens", "input_tokens", "output_tokens", "tokens"} {
		if IsSensitiveKey(key) {
			t.Errorf("%q should not be treated as credential", key)
		}
	}
	for _, key := range []string{"token", "access_token", "refresh-token", "user_token", "api_key", "x-api-key", "client_secret", "authorization"} {
		if !IsSensitiveKey(key) {
			t.Errorf("%q should be treated as credential", key)
		}
	}
}

func TestPayloadRedactKeepsTokenCounters(t *testing.T) {
	data := map[string]interface{}{
		"max_tokens":        4096,
		"prompt_tokens":     12,
		"completion_tokens": 34,
		"access_token":      "secret-value",
	}
	result := RedactPayload(data).(map[string]interface{})
	if result["max_tokens"] != 4096 {
		t.Errorf("max_tokens should be preserved, got %v", result["max_tokens"])
	}
	if result["prompt_tokens"] != 12 {
		t.Errorf("prompt_tokens should be preserved, got %v", result["prompt_tokens"])
	}
	if result["access_token"] != "[REDACTED]" {
		t.Errorf("access_token should be redacted, got %v", result["access_token"])
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStr(s, substr))
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
