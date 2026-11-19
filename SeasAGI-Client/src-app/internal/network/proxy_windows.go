//go:build windows

package network

import (
	"fmt"
	"os/exec"
	"strings"
)

type windowsProxySetter struct{}

// NewSystemProxySetter returns the SystemProxySetter for Windows.
func NewSystemProxySetter() interface {
	Set(addr string) error
	Clear() error
	IsActive() (bool, error)
	CurrentAddr() (string, error)
} {
	return &windowsProxySetter{}
}

func (w *windowsProxySetter) Set(addr string) error {
	// Set the registry entries through the reg command
	// HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings
	regBase := `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

	// Set ProxyEnable=1
	if output, err := exec.Command("reg", "add", regBase, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f").CombinedOutput(); err != nil {
		return fmt.Errorf("reg add ProxyEnable: %w: %s", err, string(output))
	}
	// Set ProxyServer
	if output, err := exec.Command("reg", "add", regBase, "/v", "ProxyServer", "/t", "REG_SZ", "/d", addr, "/f").CombinedOutput(); err != nil {
		return fmt.Errorf("reg add ProxyServer: %w: %s", err, string(output))
	}
	return nil
}

func (w *windowsProxySetter) Clear() error {
	regBase := `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	_ = exec.Command("reg", "add", regBase, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f").Run()
	return nil
}

func (w *windowsProxySetter) IsActive() (bool, error) {
	cmd := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyEnable")
	output, err := cmd.Output()
	if err != nil {
		return false, nil
	}
	return strings.Contains(string(output), "0x1"), nil
}

// CurrentAddr returns the currently active proxy address (host:port).
// It returns an empty string when the proxy is not configured or cannot be parsed,
// so callers can distinguish "this client's proxy" from "the user's own proxy".
func (w *windowsProxySetter) CurrentAddr() (string, error) {
	cmd := exec.Command("reg", "query", `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyServer")
	output, err := cmd.Output()
	if err != nil {
		return "", nil
	}
	// Output looks like: "    ProxyServer    REG_SZ    127.0.0.1:8080"
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && strings.EqualFold(fields[0], "ProxyServer") {
			return fields[len(fields)-1], nil
		}
	}
	return "", nil
}
