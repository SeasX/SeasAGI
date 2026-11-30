//go:build darwin

package network

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stubOsExecutable 替换 osExecutable 实现。
func stubOsExecutable(t *testing.T, fn func() (string, error)) {
	t.Helper()
	orig := osExecutable
	osExecutable = fn
	t.Cleanup(func() { osExecutable = orig })
}

func TestIsSystemAwake(t *testing.T) {
	// 命令失败视为唤醒
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("pmset missing")
	})
	if !isSystemAwake() {
		t.Fatal("命令失败时应视为唤醒")
	}

	// "0" 表示睡眠
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("0\n"), nil
	})
	if isSystemAwake() {
		t.Fatal("powerstate 为 0 时应视为睡眠")
	}

	// 非 "0" 视为唤醒
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("1\n"), nil
	})
	if !isSystemAwake() {
		t.Fatal("powerstate 非 0 时应视为唤醒")
	}
}

func TestCaptureNetworkID(t *testing.T) {
	// 命令失败返回空
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("networksetup missing")
	})
	if id := captureNetworkID(); id != "" {
		t.Fatalf("命令失败时应返回空，实际 %q", id)
	}

	// 成功时返回输出长度的十六进制
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("abcd"), nil
	})
	if id := captureNetworkID(); id != "4" {
		t.Fatalf("应返回输出长度的十六进制 4，实际 %q", id)
	}
}

func TestSetAutoLaunchEnableDisable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	launchAgentsDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(launchAgentsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	plistPath := filepath.Join(launchAgentsDir, "com.seasagi.desktop.plist")

	stubOsExecutable(t, func() (string, error) { return "/Applications/SeasAGI.app", nil })

	if err := SetAutoLaunch(true); err != nil {
		t.Fatalf("SetAutoLaunch(true): %v", err)
	}
	data, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("plist 未生成: %v", err)
	}
	if !strings.Contains(string(data), "/Applications/SeasAGI.app") {
		t.Fatalf("plist 应包含可执行文件路径，实际 %s", string(data))
	}

	if err := SetAutoLaunch(false); err != nil {
		t.Fatalf("SetAutoLaunch(false): %v", err)
	}
	if _, err := os.Stat(plistPath); !os.IsNotExist(err) {
		t.Fatalf("禁用后 plist 应被删除，stat err=%v", err)
	}
}

func TestSetAutoLaunchExecutableError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubOsExecutable(t, func() (string, error) { return "", errors.New("no executable") })
	if err := SetAutoLaunch(true); err == nil {
		t.Fatal("osExecutable 失败时应返回错误")
	}
}

func TestWatchSleepWakeTriggersOnWake(t *testing.T) {
	orig := sleepWakeInterval
	sleepWakeInterval = 5 * time.Millisecond
	t.Cleanup(func() { sleepWakeInterval = orig })

	// 首次返回睡眠(0)，随后返回唤醒(1)，触发 onWake 回调
	var calls int32
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		if name == "pmset" {
			if atomic.AddInt32(&calls, 1) == 1 {
				return []byte("0\n"), nil
			}
			return []byte("1\n"), nil
		}
		return []byte(""), nil
	})

	woke := make(chan struct{}, 1)
	OnWake(func() {
		select {
		case woke <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() { OnWake(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	go watchSleepWake(ctx)

	select {
	case <-woke:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("唤醒回调未触发")
	}
	cancel()
}

func TestWatchNetworkChangeTriggersOnChange(t *testing.T) {
	orig := networkChangeInterval
	networkChangeInterval = 5 * time.Millisecond
	t.Cleanup(func() { networkChangeInterval = orig })

	// captureNetworkID 返回输出长度的十六进制，故用不同长度模拟网络变化（"x"→"xx"）
	var calls int32
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		if name == "networksetup" {
			if atomic.AddInt32(&calls, 1) == 1 {
				return []byte("x"), nil
			}
			return []byte("xx"), nil
		}
		return []byte(""), nil
	})

	changed := make(chan struct{}, 1)
	OnNetworkChange(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() { OnNetworkChange(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	go watchNetworkChange(ctx)

	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("网络变化回调未触发")
	}
	cancel()
}

func TestWatchSystemEventsExitsOnCancel(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte(""), nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	WatchSystemEvents(ctx)

	// 给已启动的 goroutine 一点时间观察到取消并退出，避免其在 stub 还原后触发真实命令。
	time.Sleep(20 * time.Millisecond)
}
