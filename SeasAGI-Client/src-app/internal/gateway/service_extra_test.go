package gateway

// service.go supplemental tests: covers construction branches, health check input conversion, plugin/MCP injection, breaker/health snapshots,
// access tokens and key quota status, and the Start/Stop lifecycle. All use temporary directories and local loopback ports, with no external dependencies.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
)

func writeGatewayState(t *testing.T, state map[string]any) string {
	t.Helper()
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// newServiceFromState builds a real Service from a pre-written config file; HOME points to a temp dir to isolate the state store/logs.
func newServiceFromState(t *testing.T, state map[string]any) (*Service, *config.Service) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	path := writeGatewayState(t, state)
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, path)
	svc := NewService(0, "svc-test-token", cfgSvc, auth.NewService(), logs.NewService())
	t.Cleanup(svc.Stop)
	return svc, cfgSvc
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not satisfied before timeout")
}

// TestNewServiceWithOverrides covers the initialization branches of NewService for non-default optimization config and the channel concurrency cap.
func TestNewServiceWithOverrides(t *testing.T) {
	state := map[string]any{
		"config": map[string]any{
			"optimizations": map[string]any{
				"mode":                "value_first",
				"penalty_decay_sec":   30,
				"health_check_sec":    60,
				"health_max_failures": 7,
				"cooldown_sec":        45,
			},
		},
		"channels": []map[string]any{{
			"channel_id":     "ch-a",
			"channel_type":   "byok",
			"provider_type":  "openai",
			"base_url":       "http://127.0.0.1:1",
			"enabled":        true,
			"health_status":  "healthy",
			"weight":         1,
			"max_concurrent": 2,
		}},
	}
	svc, _ := newServiceFromState(t, state)
	if got := svc.concurrencyLimiter.GetLimit("ch-a"); got != 2 {
		t.Fatalf("initial concurrency limit = %d, want 2", got)
	}
	if svc.healthChecker == nil || svc.cooldownMgr == nil || svc.penaltyMgr == nil {
		t.Fatal("expected managers to be initialized")
	}
}

func TestNewServiceZeroHealthMaxFailures(t *testing.T) {
	svc, _ := newServiceFromState(t, map[string]any{
		"config": map[string]any{
			"optimizations": map[string]any{"health_max_failures": 0},
		},
	})
	if svc.healthChecker == nil {
		t.Fatal("health checker must be initialized")
	}
}

// TestNewServiceStateStoreInitFailure covers the degraded path when state store initialization fails (HOME points to a regular file, so the directory cannot be created).
func TestNewServiceStateStoreInitFailure(t *testing.T) {
	homeFile := filepath.Join(t.TempDir(), "home-file")
	if err := os.WriteFile(homeFile, []byte("x"), 0o644); err != nil {
		t.Fatalf("prepare HOME file: %v", err)
	}
	t.Setenv("HOME", homeFile)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfgSvc := config.NewServiceWithPath(config.AppConfig{}, cfgPath)
	svc := NewService(0, "tok", cfgSvc, auth.NewService(), logs.NewService())

	if svc.stateStore != nil {
		t.Fatal("state store should be nil when init fails")
	}
	if svc.stopAutoSave != nil {
		t.Fatal("auto-save should not start without a state store")
	}
	svc.Stop()
}

func TestServiceSimpleAccessors(t *testing.T) {
	s := &Service{}
	if s.IsRunning() {
		t.Fatal("new service must not be running")
	}
	if got := s.GetListenPort(); got != 0 {
		t.Fatalf("listen port = %d, want 0", got)
	}
	s.SetAccessToken("tok")
	if s.accessToken != "tok" {
		t.Fatalf("access token = %q", s.accessToken)
	}
}

func TestServiceKeyQuotaStatus(t *testing.T) {
	s := &Service{keyQuota: config.NewKeyQuota()}

	if _, _, ok := s.KeyQuotaStatus(); ok {
		t.Fatal("quota must be unset initially")
	}
	s.SetKeyQuota(5)
	limit, used, ok := s.KeyQuotaStatus()
	if !ok || limit != 5 || used != 0 {
		t.Fatalf("unexpected quota status: limit=%v used=%v ok=%v", limit, used, ok)
	}
	s.RemoveKeyQuota()
	if _, _, ok := s.KeyQuotaStatus(); ok {
		t.Fatal("quota should be removed")
	}
}

func TestGetCircuitBreakerSnapshot(t *testing.T) {
	open := providers.NewCircuitBreaker(1, time.Minute)
	open.RecordFailure()
	half := providers.NewCircuitBreaker(1, -time.Second)
	half.RecordFailure()
	closed := providers.NewCircuitBreaker(1, time.Minute)

	s := &Service{circuitBreakers: map[string]*providers.CircuitBreaker{
		"open":   open,
		"half":   half,
		"closed": closed,
		"nil":    nil,
	}}
	got := s.GetCircuitBreakerSnapshot()
	states := map[string]CircuitBreakerSnapshot{}
	for _, snap := range got {
		states[snap.ChannelID] = snap
	}
	if len(states) != 2 {
		t.Fatalf("expected only non-closed breakers, got %+v", got)
	}
	if states["open"].State != "open" || states["open"].CooldownSec <= 0 {
		t.Fatalf("unexpected open breaker: %+v", states["open"])
	}
	if states["half"].State != "half-open" || states["half"].CooldownSec != 0 {
		t.Fatalf("unexpected half-open breaker: %+v", states["half"])
	}
}

func TestGetHealthSnapshot(t *testing.T) {
	if got := (&Service{}).GetHealthSnapshot(); got != nil {
		t.Fatalf("nil health checker must return nil, got %v", got)
	}
	svc, _ := newServiceFromState(t, map[string]any{"config": map[string]any{}})
	if got := svc.GetHealthSnapshot(); got == nil || len(got) != 0 {
		t.Fatalf("expected empty non-nil snapshot, got %v", got)
	}
}

func TestPluginRegistryAndMCPTools(t *testing.T) {
	s := &Service{}
	if got := s.mcpTools(); got != nil {
		t.Fatalf("no provider must return nil, got %v", got)
	}

	tools := []map[string]any{{"type": "function"}}
	s.SetMCPToolProvider(func() []map[string]any { return tools })
	if got := s.mcpTools(); len(got) != 1 {
		t.Fatalf("expected injected tools, got %v", got)
	}
	s.SetMCPToolProvider(nil)
	if got := s.mcpTools(); got != nil {
		t.Fatalf("cleared provider must return nil, got %v", got)
	}

	s.SetPluginRegistry(plugin.NewRegistry())
	if s.pluginRegistry == nil {
		t.Fatal("plugin registry should be set")
	}
}

func TestHealthChannelInfos(t *testing.T) {
	channels := []config.Channel{
		{ChannelID: "platform", ChannelType: "platform", APIKey: "k"},                                              // platform skips
		{ChannelID: "byok-key", ChannelType: "byok", APIKey: "  key-1  "},                                          // single key, trimmed
		{ChannelID: "multi", ChannelType: "byok", APIKeys: []string{"", "key-2"}},                                  // multiple keys, take first non-empty
		{ChannelID: "noauth", ChannelType: "byok", ProviderSpecificConfig: map[string]string{"auth_type": "none"}}, // probe without credentials too
		{ChannelID: "needs-key", ChannelType: "byok", ProviderSpecificConfig: map[string]string{"auth_type": "apikey"}},
		{ChannelID: "oauth", ChannelType: "byok", OAuthRefreshToken: "r", OAuthTokenURL: "u"},
		{ChannelID: "implicit", ChannelType: "byok"}, // no credential declared -> allowed
	}
	infos := healthChannelInfos(channels)
	if len(infos) != 4 {
		t.Fatalf("unexpected infos: %+v", infos)
	}
	byID := map[string]providers.HealthChannelInfo{}
	for _, info := range infos {
		byID[info.ChannelID] = info
	}
	if byID["byok-key"].APIKey != "key-1" {
		t.Fatalf("single key not trimmed: %+v", byID["byok-key"])
	}
	if byID["multi"].APIKey != "key-2" {
		t.Fatalf("multi key fallback failed: %+v", byID["multi"])
	}
	for _, id := range []string{"platform", "needs-key", "oauth"} {
		if _, ok := byID[id]; ok {
			t.Fatalf("%s should be skipped from health checks", id)
		}
	}
}

func TestServiceStartStopLifecycle(t *testing.T) {
	port := freeTCPPort(t)
	svc, _ := newServiceFromState(t, map[string]any{"config": map[string]any{}})
	svc.listenPort = port

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.Start(ctx) }()

	waitUntil(t, 3*time.Second, svc.IsRunning)
	if got := svc.GetListenPort(); got != port {
		t.Fatalf("listen port = %d, want %d", got, port)
	}

	// Already running: a second Start returns nil directly and does not listen again
	if err := svc.Start(context.Background()); err != nil {
		t.Fatalf("second Start while running: %v", err)
	}

	// The service is indeed listening (confirmed with a loopback request); any non-5xx status is allowed
	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/v1/models", port)
	var status int
	waitUntil(t, 3*time.Second, func() bool {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return false
		}
		req.Header.Set("Authorization", "Bearer svc-test-token")
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		status = resp.StatusCode
		_ = resp.Body.Close()
		return true
	})
	if status >= 500 {
		t.Fatalf("/v1/models returned %d", status)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start did not return after context cancellation")
	}
}

// TestServiceStartListenError covers Start's failure rollback path when the listen port is already in use.
func TestServiceStartListenError(t *testing.T) {
	port := freeTCPPort(t)
	occupied, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer occupied.Close()

	svc, _ := newServiceFromState(t, map[string]any{"config": map[string]any{}})
	svc.listenPort = port

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err == nil {
		t.Fatal("Start must return an error when the port is in use")
	}
	if svc.IsRunning() {
		t.Fatal("running must be reset to false after a listen failure")
	}
}

func TestServiceStopWithoutStart(t *testing.T) {
	s := &Service{}
	s.Stop() // Stop on an empty service must be safe (server/stateStore etc. are all nil)
	if s.IsRunning() {
		t.Fatal("service must not be running")
	}
}

// TestServiceStartAsyncListenError covers C9: an async start must return a port-in-use error synchronously rather than swallowing it in the background.
func TestServiceStartAsyncListenError(t *testing.T) {
	port := freeTCPPort(t)
	occupied, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer occupied.Close()

	svc, _ := newServiceFromState(t, map[string]any{"config": map[string]any{}})
	svc.listenPort = port

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.StartAsync(ctx); err == nil {
		t.Fatal("StartAsync must return an error when the port is in use")
	}
	if svc.IsRunning() {
		t.Fatal("service must not be running after a bind failure")
	}
}

// TestServiceStartAsyncLifecycle and C11: when StartAsync returns nil it is already bound and running, and the port can be changed via SetListenPort on stop.
func TestServiceStartAsyncLifecycle(t *testing.T) {
	port := freeTCPPort(t)
	svc, _ := newServiceFromState(t, map[string]any{"config": map[string]any{}})
	svc.listenPort = port

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.StartAsync(ctx); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	if !svc.IsRunning() {
		t.Fatal("service must be running immediately after StartAsync returns nil")
	}
	// Repeated start stays idempotent
	if err := svc.StartAsync(ctx); err != nil {
		t.Fatalf("second StartAsync: %v", err)
	}

	// Changing the port while running does not take effect, avoiding a mismatch between reported and actual listen ports
	svc.SetListenPort(port + 1)
	if got := svc.GetListenPort(); got != port {
		t.Fatalf("listen port changed while running: got %d, want %d", got, port)
	}

	svc.Stop()
	if svc.IsRunning() {
		t.Fatal("Stop must clear running state")
	}
	svc.SetListenPort(port + 1)
	if got := svc.GetListenPort(); got != port+1 {
		t.Fatalf("listen port after stop = %d, want %d", got, port+1)
	}
}
