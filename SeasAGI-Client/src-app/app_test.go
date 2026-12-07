package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
)

// newTestApp directly constructs an App with only the services needed for the RTK/Caveman settings path.
// HOME isolation keeps logs/state stores from writing to the real user directory.
func newTestApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, filepath.Join(t.TempDir(), "config.json"))
	return &App{
		authSvc:    auth.NewService(),
		configSvc:  cfgSvc,
		gatewaySvc: gateway.NewService(0, "test-token", cfgSvc, auth.NewService(), logs.NewService()),
		logSvc:     logs.NewService(),
	}
}

// TestAppSetRTKSettingsPersistsConfig covers the binding layer behind the settings page "enable button":
// SetRTKSettings must fully persist both RTK and Caveman values for the gateway's next request.
func TestAppSetRTKSettingsPersistsConfig(t *testing.T) {
	app := newTestApp(t)

	if err := app.SetRTKSettings(false, 8000, true, "terse"); err != nil {
		t.Fatalf("SetRTKSettings: %v", err)
	}

	cfg := app.configSvc.GetConfig()
	if cfg.RTKEnabled {
		t.Error("RTKEnabled = true, want false")
	}
	if cfg.RTKMaxOutputChars != 8000 {
		t.Errorf("RTKMaxOutputChars = %d, want 8000", cfg.RTKMaxOutputChars)
	}
	if !cfg.CavemanEnabled || cfg.CavemanStyle != "terse" {
		t.Errorf("Caveman = (%v, %q), want (true, terse)", cfg.CavemanEnabled, cfg.CavemanStyle)
	}
}

// TestAppSetRTKSettingsRejectsInvalidStyle an invalid style must be rejected at the validation layer,
// and no configuration may be written (avoiding a silent downgrade to concise during injection).
func TestAppSetRTKSettingsRejectsInvalidStyle(t *testing.T) {
	app := newTestApp(t)

	if err := app.SetRTKSettings(true, 8000, true, "shouty"); err == nil {
		t.Fatal("SetRTKSettings with invalid style should fail")
	}

	// After rejection, configuration must keep its initial values (enabled/style not written).
	cfg := app.configSvc.GetConfig()
	if cfg.RTKEnabled {
		t.Error("RTKEnabled must stay false after rejected call")
	}
	if cfg.CavemanEnabled || cfg.CavemanStyle != "" {
		t.Errorf("Caveman = (%v, %q), want untouched (false, \"\")", cfg.CavemanEnabled, cfg.CavemanStyle)
	}
}

// TestAppSetRTKSettingsAcceptsEmptyStyle an empty style means "keep the existing value" and must be allowed.
func TestAppSetRTKSettingsAcceptsEmptyStyle(t *testing.T) {
	app := newTestApp(t)

	if err := app.SetRTKSettings(true, 8000, true, ""); err != nil {
		t.Fatalf("SetRTKSettings with empty style: %v", err)
	}
	if cfg := app.configSvc.GetConfig(); !cfg.RTKEnabled {
		t.Error("RTKEnabled = false, want true")
	}
}

// TestCurlCommandUsesCredentialPlaceholders verifies that the curl command returned to the Playground
// uses only environment-variable placeholders and contains no plaintext credentials (CL-S2).
func TestCurlCommandUsesCredentialPlaceholders(t *testing.T) {
	headers := map[string]string{
		"channel": curlChannelKeyAuthHeader,
		"local":   curlLocalTokenAuthHeader,
	}
	for name, header := range headers {
		if !strings.Contains(header, "$") {
			t.Fatalf("%s 鉴权头必须是环境变量占位符，got %q", name, header)
		}
		cmd := buildCurlCommand("http://127.0.0.1:4318/v1/images/generations", []string{header}, `{"prompt":"p"}`)
		for _, secret := range []string{"sk-", "oauth_", "Bearer eyJ"} {
			if strings.Contains(cmd, secret) {
				t.Fatalf("%s curl 命令不得包含明文凭证 %q: %s", name, secret, cmd)
			}
		}
	}
}

// TestPlaygroundPostKeepsStatusOnNonJSON verifies that when the upstream returns plain text (e.g. a gateway 404),
// Playground still gets the real status code and error summary instead of only seeing "failed to parse response".
func TestPlaygroundPostKeepsStatusOnNonJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found"))
	}))
	defer srv.Close()

	result, status, err := playgroundPost(context.Background(), srv.URL, nil, []byte(`{}`))
	if err != nil {
		t.Fatalf("playgroundPost 不应返回解析错误: %v", err)
	}
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatalf("error 字段应为对象，got %#v", result["error"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "404 page not found") {
		t.Fatalf("error.message 应保留响应体摘要，got %q", msg)
	}
}
