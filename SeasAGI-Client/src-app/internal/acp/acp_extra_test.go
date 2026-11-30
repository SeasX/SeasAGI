package acp

import (
	"os/exec"
	"testing"
	"time"
)

func TestACPRegistryAccessor(t *testing.T) {
	mgr := NewAcpManager()
	if mgr.Registry() == nil {
		t.Fatal("Registry() 不应返回 nil")
	}
}

// TestACPRegistryDetectAvailable 覆盖可用 agent 探测的成功与失败分支。
func TestACPRegistryDetectAvailable(t *testing.T) {
	r := NewRegistry()
	r.Register(AgentInfo{Name: "cat-agent", Binary: "cat"})
	r.Register(AgentInfo{Name: "missing-agent", Binary: "nonexistent_binary_xyz123"})

	available := r.DetectAvailable()
	found := false
	for _, name := range available {
		if name == "cat-agent" {
			found = true
		}
		if name == "missing-agent" {
			t.Fatal("不存在的二进制不应被探测为可用")
		}
	}
	if !found {
		t.Fatalf("cat-agent 应被探测为可用，实际 %v", available)
	}
}

// TestACPRegistryIsAvailableUnknown 覆盖查询未注册 agent 的分支。
func TestACPRegistryIsAvailableUnknown(t *testing.T) {
	r := NewRegistry()
	if r.IsAvailable("no-such-agent") {
		t.Fatal("未注册 agent 应返回不可用")
	}
}

// TestACPRegistryIsAvailableCache 覆盖可用性缓存命中的分支。
func TestACPRegistryIsAvailableCache(t *testing.T) {
	r := NewRegistry()
	r.Register(AgentInfo{Name: "cat-agent", Binary: "cat"})
	if !r.IsAvailable("cat-agent") {
		t.Fatal("第一次查询应探测为可用")
	}
	if !r.IsAvailable("cat-agent") {
		t.Fatal("第二次查询应命中缓存并返回可用")
	}
}

// TestACPSpawnWithEnv 覆盖 Spawn 注入环境变量数组的分支。
func TestACPSpawnWithEnv(t *testing.T) {
	mgr := NewAcpManager()
	session, err := mgr.Spawn("env-agent", "cat", nil, []string{"FOO=bar"})
	if err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	if session.ID != "env-agent" {
		t.Fatalf("unexpected session id: %s", session.ID)
	}
	mgr.Kill("env-agent")
}

// TestACPSpawnStartError 覆盖启动子进程失败的分支。
func TestACPSpawnStartError(t *testing.T) {
	mgr := NewAcpManager()
	if _, err := mgr.Spawn("bad-agent", "nonexistent_binary_xyz123", nil, nil); err == nil {
		t.Fatal("不存在的二进制应导致 Spawn 失败")
	}
}

// TestACPSendPromptZeroTimeout 覆盖 timeoutMs<=0 时回退默认超时的分支。
func TestACPSendPromptZeroTimeout(t *testing.T) {
	mgr := NewAcpManager()
	if _, err := mgr.Spawn("cat-agent", "cat", nil, nil); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	defer mgr.Kill("cat-agent")

	// 无输出时应在 2s 空闲后返回，而不是等待 120s 默认超时。
	start := time.Now()
	_, err := mgr.SendPrompt("cat-agent", "hello", 0)
	if err != nil {
		t.Fatalf("空闲检测应正常返回: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("应在空闲超时后返回，实际耗时 %v", elapsed)
	}
}

// TestACPSendPromptTimeout 覆盖持续输出下等待整体超时的分支。
func TestACPSendPromptTimeout(t *testing.T) {
	if _, err := exec.LookPath("yes"); err != nil {
		t.Skip("yes 命令不可用，跳过超时分支测试")
	}
	mgr := NewAcpManager()
	if _, err := mgr.Spawn("yes-agent", "yes", nil, nil); err != nil {
		t.Fatalf("spawn failed: %v", err)
	}
	defer mgr.Kill("yes-agent")

	start := time.Now()
	_, err := mgr.SendPrompt("yes-agent", "hello", 200)
	if err == nil {
		t.Fatal("持续输出时应触发整体超时")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("超时应接近 200ms，实际耗时 %v", elapsed)
	}
}
