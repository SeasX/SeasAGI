//go:build darwin

package network

import (
	"errors"
	"strings"
	"testing"
)

// stubCommandOutput replaces the commandOutput implementation, restored by t.Cleanup after the test.
func stubCommandOutput(t *testing.T, fn func(name string, args ...string) ([]byte, error)) {
	t.Helper()
	orig := commandOutput
	commandOutput = fn
	t.Cleanup(func() { commandOutput = orig })
}

// stubCommandCombinedOutput replaces the commandCombinedOutput implementation.
func stubCommandCombinedOutput(t *testing.T, fn func(name string, args ...string) ([]byte, error)) {
	t.Helper()
	orig := commandCombinedOutput
	commandCombinedOutput = fn
	t.Cleanup(func() { commandCombinedOutput = orig })
}

// stubCommandRun replaces the commandRun implementation.
func stubCommandRun(t *testing.T, fn func(name string, args ...string) error) {
	t.Helper()
	orig := commandRun
	commandRun = fn
	t.Cleanup(func() { commandRun = orig })
}

func TestDarwinDetectNetworkServicePrefersWiFi(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		if name != "networksetup" {
			return nil, errors.New("unexpected command")
		}
		return []byte("An asterisk (*) denotes a disabled service.\nWi-Fi\nEthernet\nUSB 10/100/1000 LAN\n"), nil
	})

	d := &darwinProxySetter{}
	svc, err := d.detectNetworkService()
	if err != nil {
		t.Fatalf("detectNetworkService: %v", err)
	}
	if svc != "Wi-Fi" {
		t.Fatalf("应优先选择 Wi-Fi，实际 %q", svc)
	}

	// A second call should hit the cache: even if the command is changed to error, the cached value should still be returned
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	svc2, err := d.detectNetworkService()
	if err != nil || svc2 != "Wi-Fi" {
		t.Fatalf("缓存命中应返回 (Wi-Fi, nil)，实际 (%q, %v)", svc2, err)
	}
}

func TestDarwinDetectNetworkServicePrefersEthernet(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("USB 10/100/1000 LAN\nEthernet\nThunderbolt Bridge\n"), nil
	})
	d := &darwinProxySetter{}
	svc, err := d.detectNetworkService()
	if err != nil {
		t.Fatalf("detectNetworkService: %v", err)
	}
	if svc != "Ethernet" {
		t.Fatalf("在有 Wi-Fi 时无、存在 Ethernet 时应选择 Ethernet，实际 %q", svc)
	}
}

func TestDarwinDetectNetworkServiceFallbackFirstNonCommentLine(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("An asterisk (*) denotes a disabled service.\nThunderbolt Bridge\n"), nil
	})
	d := &darwinProxySetter{}
	svc, err := d.detectNetworkService()
	if err != nil {
		t.Fatalf("detectNetworkService: %v", err)
	}
	if svc != "Thunderbolt Bridge" {
		t.Fatalf("应回退到首个非注释行，实际 %q", svc)
	}
}

func TestDarwinDetectNetworkServiceNoService(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte("An asterisk (*) denotes a disabled service.\n\n"), nil
	})
	d := &darwinProxySetter{}
	if _, err := d.detectNetworkService(); err == nil {
		t.Fatal("无可用服务时应返回错误")
	}
}

func TestDarwinDetectNetworkServiceCommandError(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("networksetup missing")
	})
	d := &darwinProxySetter{}
	if _, err := d.detectNetworkService(); err == nil {
		t.Fatal("命令失败时应返回错误")
	}
}

func TestDarwinProxySetSuccess(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}

	var setCmds []string
	stubCommandCombinedOutput(t, func(name string, args ...string) ([]byte, error) {
		setCmds = append(setCmds, name+" "+strings.Join(args, " "))
		return []byte("ok"), nil
	})

	if err := d.Set("127.0.0.1:8080"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if len(setCmds) != 2 {
		t.Fatalf("应调用 2 次 networksetup，实际 %d 次: %v", len(setCmds), setCmds)
	}
	if !strings.Contains(setCmds[0], "-setwebproxy") || !strings.Contains(setCmds[0], "127.0.0.1") {
		t.Fatalf("首个命令应为 -setwebproxy：%s", setCmds[0])
	}
	if !strings.Contains(setCmds[1], "-setsecurewebproxy") {
		t.Fatalf("第二个命令应为 -setsecurewebproxy：%s", setCmds[1])
	}
}

func TestDarwinProxySetDetectError(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	d := &darwinProxySetter{}
	if err := d.Set("127.0.0.1:8080"); err == nil {
		t.Fatal("检测服务失败时应返回错误")
	}
}

func TestDarwinProxySetInvalidAddr(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	stubCommandCombinedOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, nil
	})
	if err := d.Set("no-port"); err == nil {
		t.Fatal("非法地址应返回错误")
	}
}

func TestDarwinProxySetWebProxyError(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	stubCommandCombinedOutput(t, func(name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "-setwebproxy" {
			return []byte("denied"), errors.New("exit status 1")
		}
		return nil, nil
	})
	if err := d.Set("127.0.0.1:8080"); err == nil {
		t.Fatal("setwebproxy 失败时应返回错误")
	}
}

func TestDarwinProxySetSecureWebProxyError(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	stubCommandCombinedOutput(t, func(name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "-setsecurewebproxy" {
			return []byte("denied"), errors.New("exit status 1")
		}
		return nil, nil
	})
	if err := d.Set("127.0.0.1:8080"); err == nil {
		t.Fatal("setsecurewebproxy 失败时应返回错误")
	}
}

func TestDarwinProxyClear(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	var runCmds []string
	stubCommandRun(t, func(name string, args ...string) error {
		runCmds = append(runCmds, name+" "+strings.Join(args, " "))
		return nil
	})
	if err := d.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(runCmds) != 2 {
		t.Fatalf("应调用 2 次 networksetup，实际 %d 次: %v", len(runCmds), runCmds)
	}
}

func TestDarwinProxyClearDetectError(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	d := &darwinProxySetter{}
	if err := d.Clear(); err == nil {
		t.Fatal("检测服务失败时 Clear 应返回错误")
	}
}

func TestDarwinProxyIsActive(t *testing.T) {
	stub := func(out string, err error) {
		stubCommandOutputAt(t, "Wi-Fi", out, err)
	}

	stub("Enabled: Yes\nServer: 127.0.0.1\n", nil)
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	active, err := d.IsActive()
	if err != nil || !active {
		t.Fatalf("Enabled: Yes 时应为 (true, nil)，实际 (%v, %v)", active, err)
	}

	stub("Enabled: No\n", nil)
	d = &darwinProxySetter{networkService: "Wi-Fi"}
	active, err = d.IsActive()
	if err != nil || active {
		t.Fatalf("Enabled: No 时应为 (false, nil)，实际 (%v, %v)", active, err)
	}

	stub("", errors.New("boom"))
	d = &darwinProxySetter{networkService: "Wi-Fi"}
	active, err = d.IsActive()
	if err != nil || active {
		t.Fatalf("命令失败时应为 (false, nil)，实际 (%v, %v)", active, err)
	}
}

func TestDarwinProxyIsActiveDetectError(t *testing.T) {
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	d := &darwinProxySetter{}
	if _, err := d.IsActive(); err == nil {
		t.Fatal("检测服务失败时 IsActive 应返回错误")
	}
}

func TestDarwinProxyCurrentAddr(t *testing.T) {
	d := &darwinProxySetter{networkService: "Wi-Fi"}

	cases := []struct {
		name string
		out  string
		want string
	}{
		{"启用并带 host/port", "Enabled : Yes\nServer: 127.0.0.1\nPort: 8080\n", "127.0.0.1:8080"},
		{"大小写不敏感", "Enabled: yes\nServer: h\nPort: 1\n", "h:1"},
		{"未启用", "Enabled: No\nServer: 127.0.0.1\nPort: 8080\n", ""},
		{"缺少 port", "Enabled: Yes\nServer: 127.0.0.1\n", ""},
		{"含无冒号行", "garbage line\nEnabled: Yes\nServer: h\nPort: 1\n", "h:1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubCommandOutputAt(t, "Wi-Fi", c.out, nil)
			got, err := d.CurrentAddr()
			if err != nil {
				t.Fatalf("CurrentAddr: %v", err)
			}
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestDarwinProxyCurrentAddrErrors(t *testing.T) {
	// Command fails -> ("", nil)
	stubCommandOutputAt(t, "Wi-Fi", "", errors.New("boom"))
	d := &darwinProxySetter{networkService: "Wi-Fi"}
	got, err := d.CurrentAddr()
	if err != nil || got != "" {
		t.Fatalf("命令失败时应为 (\"\", nil)，实际 (%q, %v)", got, err)
	}

	// Detection service fails -> return an error
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	d = &darwinProxySetter{}
	if _, err := d.CurrentAddr(); err == nil {
		t.Fatal("检测服务失败时 CurrentAddr 应返回错误")
	}
}

func TestSplitHostPort(t *testing.T) {
	host, port, err := splitHostPort("127.0.0.1:8080")
	if err != nil || host != "127.0.0.1" || port != "8080" {
		t.Fatalf("got (%q, %q, %v)", host, port, err)
	}
	if _, _, err := splitHostPort("noport"); err == nil {
		t.Fatal("缺少端口时应返回错误")
	}
}

func TestNewSystemProxySetterDarwin(t *testing.T) {
	sps := NewSystemProxySetter()
	if _, ok := sps.(*darwinProxySetter); !ok {
		t.Fatalf("darwin 下应返回 *darwinProxySetter，实际 %T", sps)
	}
}

// stubCommandOutputAt returns the specified output for networksetup -getwebproxy and empty for other commands.
func stubCommandOutputAt(t *testing.T, service, out string, err error) {
	t.Helper()
	stubCommandOutput(t, func(name string, args ...string) ([]byte, error) {
		return []byte(out), err
	})
}
