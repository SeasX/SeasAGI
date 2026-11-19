package proxy

import (
	"testing"
	"time"
)

// --- Egress IP tests ---

func TestEgressIPCache(t *testing.T) {
	mgr := NewEgressManager("", 5*time.Minute)
	// Manually populate the cache
	mgr.mu.Lock()
	mgr.cache["proxy1:8080"] = &egressEntry{IP: "1.2.3.4", ProxyAddr: "proxy1:8080", CheckedAt: time.Now()}
	mgr.cache[""] = &egressEntry{IP: "5.6.7.8", ProxyAddr: "", CheckedAt: time.Now()}
	mgr.mu.Unlock()

	// Cache hit
	ip, err := mgr.DetectEgressIP("proxy1:8080")
	if err != nil {
		t.Fatalf("expected cached IP, got error: %v", err)
	}
	if ip != "1.2.3.4" {
		t.Fatalf("expected 1.2.3.4, got %s", ip)
	}

	// Direct-connection cache
	ip, err = mgr.DetectEgressIP("")
	if err != nil {
		t.Fatalf("expected cached direct IP, got error: %v", err)
	}
	if ip != "5.6.7.8" {
		t.Fatalf("expected 5.6.7.8, got %s", ip)
	}
}

func TestEgressIPCacheExpiry(t *testing.T) {
	mgr := NewEgressManager("", 50*time.Millisecond)
	mgr.mu.Lock()
	mgr.cache["proxy1:8080"] = &egressEntry{IP: "1.2.3.4", ProxyAddr: "proxy1:8080", CheckedAt: time.Now()}
	mgr.mu.Unlock()

	// Cache hit immediately
	ip, err := mgr.DetectEgressIP("proxy1:8080")
	if err != nil || ip != "1.2.3.4" {
		t.Fatalf("expected cached 1.2.3.4, got %s err=%v", ip, err)
	}

	// Wait for the cache to expire
	time.Sleep(60 * time.Millisecond)
	// After expiry it attempts a real probe, but the echo service is unreachable, so an error should be returned
	_, err = mgr.DetectEgressIP("proxy1:8080")
	if err == nil {
		t.Fatal("expected error after cache expiry (no echo service)")
	}
}

func TestEgressIPSharingDetection(t *testing.T) {
	mgr := NewEgressManager("", 5*time.Minute)
	mgr.SetRotationGroup("openai", "auth0-group")
	mgr.SetRotationGroup("codex", "auth0-group")
	mgr.SetRotationGroup("anthropic", "anthropic-group")

	// Manually populate the cache — two providers share the same IP
	mgr.mu.Lock()
	mgr.cache["proxy-a:8080"] = &egressEntry{IP: "10.0.0.1", ProxyAddr: "proxy-a:8080", CheckedAt: time.Now()}
	mgr.cache["proxy-b:8080"] = &egressEntry{IP: "10.0.0.1", ProxyAddr: "proxy-b:8080", CheckedAt: time.Now()}
	mgr.mu.Unlock()

	proxyMap := map[string]string{
		"openai":    "proxy-a:8080",
		"codex":     "proxy-b:8080",
		"anthropic": "proxy-c:8080",
	}

	results := mgr.AnalyzeEgressSharing(proxyMap)
	if len(results) == 0 {
		t.Fatal("expected sharing detection for auth0-group")
	}
	found := false
	for _, r := range results {
		if r.Group == "auth0-group" && r.Shared {
			found = true
			if len(r.SharedIPs) == 0 {
				t.Fatal("shared IPs should not be empty")
			}
		}
	}
	if !found {
		t.Fatal("auth0-group sharing not detected")
	}
}

func TestEgressIPNoSharing(t *testing.T) {
	mgr := NewEgressManager("", 5*time.Minute)
	mgr.SetRotationGroup("openai", "auth0-group")
	mgr.SetRotationGroup("codex", "auth0-group")

	// Different IPs
	mgr.mu.Lock()
	mgr.cache["proxy-a:8080"] = &egressEntry{IP: "10.0.0.1", ProxyAddr: "proxy-a:8080", CheckedAt: time.Now()}
	mgr.cache["proxy-b:8080"] = &egressEntry{IP: "10.0.0.2", ProxyAddr: "proxy-b:8080", CheckedAt: time.Now()}
	mgr.mu.Unlock()

	proxyMap := map[string]string{
		"openai": "proxy-a:8080",
		"codex":  "proxy-b:8080",
	}

	results := mgr.AnalyzeEgressSharing(proxyMap)
	if len(results) != 0 {
		t.Fatal("should not detect sharing when IPs differ")
	}
}

// --- Health Check tests ---

func TestProxyHealthTCPProbe(t *testing.T) {
	// Use a port that will not be listening
	hc := NewHealthChecker(100*time.Millisecond, 30*time.Second, 2*time.Second)
	reachable := hc.IsReachable("127.0.0.1:1") // Port 1 is usually unreachable
	if reachable {
		t.Fatal("port 1 should not be reachable")
	}
}

func TestProxyHealthCache(t *testing.T) {
	hc := NewHealthChecker(100*time.Millisecond, 30*time.Second, 2*time.Second)

	// Probe an unreachable address
	hc.IsReachable("127.0.0.1:1")

	// A second lookup should hit the cache (unhealthy entries are cached for 2s)
	statuses := hc.GetAllStatuses()
	if len(statuses) == 0 {
		t.Fatal("expected cached health status")
	}
	if statuses[0].Reachable {
		t.Fatal("expected unreachable status in cache")
	}
}

// --- Distribution tests ---

func TestProxyDistribution1to1(t *testing.T) {
	pool := []string{"proxy-a:8080", "proxy-b:8080", "proxy-c:8080"}
	providers := []string{"openai", "codex", "anthropic"}

	plan := PlanDistribution(pool, providers)
	if len(plan.Conflicts) != 0 {
		t.Fatalf("expected no conflicts, got %v", plan.Conflicts)
	}
	if len(plan.Assignments) != 3 {
		t.Fatalf("expected 3 assignments, got %d", len(plan.Assignments))
	}
	if !ValidateDistribution(plan.Assignments) {
		t.Fatal("distribution should be valid 1:1")
	}
}

func TestProxyDistributionNoConflict(t *testing.T) {
	pool := []string{"proxy-a:8080", "proxy-b:8080"}
	providers := []string{"openai", "codex"}

	plan := PlanDistribution(pool, providers)
	if !ValidateDistribution(plan.Assignments) {
		t.Fatal("distribution should be valid")
	}
	if plan.Assignments["openai"] == plan.Assignments["codex"] {
		t.Fatal("openai and codex should not share same proxy")
	}
}

func TestProxyDistributionConflict(t *testing.T) {
	pool := []string{"proxy-a:8080"}
	providers := []string{"openai", "codex", "anthropic"}

	plan := PlanDistribution(pool, providers)
	if len(plan.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicts, got %d", len(plan.Conflicts))
	}
	if len(plan.Assignments) != 1 {
		t.Fatalf("expected 1 assignment, got %d", len(plan.Assignments))
	}
}

func TestProxyDistributionValidate(t *testing.T) {
	// Two providers share the same proxy → invalid
	assignments := map[string]string{
		"openai": "proxy-a:8080",
		"codex":  "proxy-a:8080",
	}
	if ValidateDistribution(assignments) {
		t.Fatal("should detect shared proxy as invalid")
	}

	// 1:1 → valid
	assignments = map[string]string{
		"openai": "proxy-a:8080",
		"codex":  "proxy-b:8080",
	}
	if !ValidateDistribution(assignments) {
		t.Fatal("should be valid 1:1")
	}
}
