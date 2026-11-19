package mitm

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

// mockTrustInstaller is a test mock of TrustInstaller.
type mockTrustInstaller struct {
	installed   bool
	installErr  error
	uninstallMu sync.Mutex
	uninstalled bool
}

func (m *mockTrustInstaller) Install(caPEM []byte) error {
	if m.installErr != nil {
		return m.installErr
	}
	m.installed = true
	return nil
}

func (m *mockTrustInstaller) Uninstall() error {
	m.uninstallMu.Lock()
	defer m.uninstallMu.Unlock()
	m.installed = false
	m.uninstalled = true
	return nil
}

func (m *mockTrustInstaller) IsInstalled() (bool, error) {
	return m.installed, nil
}

// mockSystemProxySetter is a test mock of SystemProxySetter.
type mockSystemProxySetter struct {
	mu         sync.Mutex
	active     bool
	addr       string
	setErr     error
	clearErr   error
	setCount   int
	clearCount int
}

func (m *mockSystemProxySetter) Set(addr string) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.mu.Lock()
	m.active = true
	m.addr = addr
	m.setCount++
	m.mu.Unlock()
	return nil
}

func (m *mockSystemProxySetter) Clear() error {
	if m.clearErr != nil {
		return m.clearErr
	}
	m.mu.Lock()
	m.active = false
	m.addr = ""
	m.clearCount++
	m.mu.Unlock()
	return nil
}

func (m *mockSystemProxySetter) IsActive() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active, nil
}

func (m *mockSystemProxySetter) CurrentAddr() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return "", nil
	}
	return m.addr, nil
}

// freePort reserves a free port to avoid concurrent tests contending for a fixed 8080.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func setupTestManagerWithPort(t *testing.T, port int) *Manager {
	t.Helper()
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	mgr := NewManagerWithPort(ca, rules, "http://127.0.0.1:9999", port) // nonexistent gateway; the test does not actually forward
	return mgr
}

func setupTestManager(t *testing.T) *Manager {
	t.Helper()
	return setupTestManagerWithPort(t, freePort(t))
}

func TestStartStopLifecycle(t *testing.T) {
	mgr := setupTestManager(t)

	status := mgr.GetStatus()
	if status.State != StateStopped {
		t.Fatalf("initial state: got %s, want stopped", status.State)
	}

	ctx := context.Background()
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	status = mgr.GetStatus()
	if status.State != StateRunning {
		t.Fatalf("after Start: got %s, want running", status.State)
	}

	if err := mgr.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	status = mgr.GetStatus()
	if status.State != StateStopped {
		t.Fatalf("after Stop: got %s, want stopped", status.State)
	}
}

func TestStartIdempotent(t *testing.T) {
	mgr := setupTestManager(t)
	ctx := context.Background()

	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Starting again should not error
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("second Start should be idempotent: %v", err)
	}

	_ = mgr.Stop()
}

func TestStopIdempotent(t *testing.T) {
	mgr := setupTestManager(t)
	ctx := context.Background()

	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	_ = mgr.Stop()
	// Stopping again should not panic
	if err := mgr.Stop(); err != nil {
		t.Fatalf("second Stop should be idempotent: %v", err)
	}
}

func TestGetStatus(t *testing.T) {
	port := freePort(t)
	mgr := setupTestManagerWithPort(t, port)
	ctx := context.Background()

	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	status := mgr.GetStatus()
	if status.State != StateRunning {
		t.Errorf("state: got %s, want running", status.State)
	}
	if status.ProxyPort != port {
		t.Errorf("proxy_port: got %d, want %d", status.ProxyPort, port)
	}
	if status.RulesCount != len(defaultRuleDomains) {
		t.Errorf("rules_count: got %d, want %d", status.RulesCount, len(defaultRuleDomains))
	}

	_ = mgr.Stop()
}

func TestManagerRulesDynamicUpdate(t *testing.T) {
	mgr := setupTestManager(t)

	initial := mgr.GetStatus().RulesCount
	if err := mgr.AddRule("api.test.com"); err != nil {
		t.Fatalf("AddRule: %v", err)
	}
	if mgr.GetStatus().RulesCount != initial+1 {
		t.Errorf("count after Add: got %d, want %d", mgr.GetStatus().RulesCount, initial+1)
	}

	if err := mgr.RemoveRule("api.test.com"); err != nil {
		t.Fatalf("RemoveRule: %v", err)
	}
	if mgr.GetStatus().RulesCount != initial {
		t.Errorf("count after Remove: got %d, want %d", mgr.GetStatus().RulesCount, initial)
	}
}

func TestStartProxyFailureRollback(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}

	// Occupy port 8080 first to make the Proxy fail to start
	// Use an already-occupied port -- create the first Manager to occupy the port
	mgr1 := setupTestManager(t)
	ctx := context.Background()
	_ = mgr1.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// The second Manager tries to use the same port
	rules := NewDefaultRules()
	mgr2 := NewManagerWithPort(ca, rules, "http://127.0.0.1:9999", mgr1.status.ProxyPort)

	if err := mgr2.Start(ctx); err == nil {
		t.Fatal("Start should return error when proxy fails to bind")
	}

	status := mgr2.GetStatus()
	if status.State != StateError {
		t.Errorf("state: got %s, want error", status.State)
	}
	if status.LastError == "" {
		t.Error("last_error should not be empty on failure")
	}

	_ = mgr1.Stop()
	_ = mgr2.Stop()
}

func TestManagerStartWithTrustAndProxy(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	mgr := NewManager(ca, rules, "http://127.0.0.1:9999")

	trust := &mockTrustInstaller{}
	proxy := &mockSystemProxySetter{}
	mgr.SetTrustInstaller(trust)
	mgr.SetSystemProxySetter(proxy)

	ctx := context.Background()
	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	status := mgr.GetStatus()
	if status.State != StateRunning {
		t.Errorf("state: got %s, want running", status.State)
	}
	if !status.CAInstalled {
		t.Error("CAInstalled should be true")
	}
	if !status.CATrusted {
		t.Error("CATrusted should be true after trust installer succeeds")
	}
	if !status.SystemProxy {
		t.Error("SystemProxy should be true")
	}
	if !status.SystemProxyOwned {
		t.Error("SystemProxyOwned should be true")
	}
	if !trust.installed {
		t.Error("trust should be installed")
	}

	_ = mgr.Stop()

	// The system proxy should be cleared after Stop
	proxy.mu.Lock()
	clearCount := proxy.clearCount
	proxy.mu.Unlock()
	if clearCount == 0 {
		t.Error("system proxy should have been cleared on Stop")
	}
}

func TestManagerStopCleansAll(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	mgr := NewManager(ca, rules, "http://127.0.0.1:9999")

	proxy := &mockSystemProxySetter{}
	mgr.SetSystemProxySetter(proxy)

	ctx := context.Background()
	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	_ = mgr.Stop()

	active, _ := proxy.IsActive()
	if active {
		t.Error("system proxy should be inactive after Stop")
	}

	status := mgr.GetStatus()
	if status.State != StateStopped {
		t.Errorf("state: got %s, want stopped", status.State)
	}
}

func TestStartCleansResidualSystemProxy(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	mgr := NewManager(ca, rules, "http://127.0.0.1:9999")

	proxy := &mockSystemProxySetter{}
	// Simulate a residual system proxy left by this client (address points to the local MITM port)
	proxy.active = true
	proxy.addr = mgr.proxyAddr
	mgr.SetSystemProxySetter(proxy)

	ctx := context.Background()
	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// A residual proxy (pointing to this client) should be cleared first, then set again
	proxy.mu.Lock()
	clearCount := proxy.clearCount
	setCount := proxy.setCount
	proxy.mu.Unlock()
	if clearCount < 1 {
		t.Error("residual SeasAGI system proxy should have been cleared before start")
	}
	if setCount < 1 {
		t.Error("system proxy should have been set after residual cleanup")
	}

	_ = mgr.Stop()
}

func TestStartKeepsForeignSystemProxy(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	mgr := NewManager(ca, rules, "http://127.0.0.1:9999")

	proxy := &mockSystemProxySetter{}
	// Simulate the user's own proxy (not this client's address)
	proxy.active = true
	proxy.addr = "10.0.0.1:3128"
	mgr.SetSystemProxySetter(proxy)

	ctx := context.Background()
	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// The user's own proxy should not be cleared during Start
	proxy.mu.Lock()
	clearCountBeforeStop := proxy.clearCount
	proxy.mu.Unlock()
	if clearCountBeforeStop != 0 {
		t.Errorf("foreign system proxy must not be cleared on start, clearCount=%d", clearCountBeforeStop)
	}

	// But startup writes this client's proxy config (overwriting)
	proxy.mu.Lock()
	proxy.active = true
	proxy.addr = "10.0.0.1:3128" // Simulate the user switching back to their own proxy while running
	proxy.mu.Unlock()

	_ = mgr.Stop()

	// After the user switches to their own proxy while running, Stop should not clear it either
	proxy.mu.Lock()
	clearCountAfterStop := proxy.clearCount
	proxy.mu.Unlock()
	if clearCountAfterStop != clearCountBeforeStop {
		t.Errorf("foreign system proxy must not be cleared on stop, got %d", clearCountAfterStop)
	}
}

func TestStartIdempotentAlreadyRunning(t *testing.T) {
	mgr := setupTestManager(t)
	ctx := context.Background()

	_ = mgr.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Starting again should not error and should not change the state
	if err := mgr.Start(ctx); err != nil {
		t.Fatalf("second Start should be idempotent: %v", err)
	}

	status := mgr.GetStatus()
	if status.State != StateRunning {
		t.Errorf("state should remain running, got %s", status.State)
	}

	_ = mgr.Stop()
}

func TestStartProxyNotHealthyGate(t *testing.T) {
	dir := t.TempDir()
	ca, err := NewCA(dir)
	if err != nil {
		t.Fatalf("NewCA: %v", err)
	}
	rules := NewDefaultRules()
	proxy := &mockSystemProxySetter{}

	// Occupy the same port first to make the Proxy fail to start
	mgr1 := setupTestManager(t)
	ctx := context.Background()
	_ = mgr1.Start(ctx)
	time.Sleep(50 * time.Millisecond)

	// Starting mgr2 fails due to the occupied port and the proxy is unhealthy, so the system proxy should not be set
	mgr := NewManagerWithPort(ca, rules, "http://127.0.0.1:9999", mgr1.status.ProxyPort)
	mgr.SetSystemProxySetter(proxy)

	if err := mgr.Start(ctx); err == nil {
		t.Fatal("Start should return error when proxy is unhealthy")
	}

	status := mgr.GetStatus()
	if status.State != StateError {
		t.Errorf("state: got %s, want error", status.State)
	}
	if status.SystemProxy {
		t.Error("system proxy should not be set when proxy is unhealthy")
	}

	_ = mgr1.Stop()
	_ = mgr.Stop()
}
