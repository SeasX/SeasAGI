//go:build linux

package network

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type linuxProxySetter struct{}

// NewSystemProxySetter returns the SystemProxySetter for Linux.
// Only the GNOME desktop environment is supported; other environments return an explicit error.
func NewSystemProxySetter() interface {
	Set(addr string) error
	Clear() error
	IsActive() (bool, error)
	CurrentAddr() (string, error)
} {
	return &linuxProxySetter{}
}

func (l *linuxProxySetter) Set(addr string) error {
	if !isGNOME() {
		return fmt.Errorf("unsupported desktop environment: only GNOME is supported")
	}

	host, port, err := splitHostPortLinux(addr)
	if err != nil {
		return err
	}

	// gsettings org.gnome.system.proxy mode 'manual'
	if output, err := exec.Command("gsettings", "set", "org.gnome.system.proxy", "mode", "manual").CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set mode: %w: %s", err, string(output))
	}
	// Set host
	if output, err := exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "host", host).CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set http host: %w: %s", err, string(output))
	}
	// Set port
	if output, err := exec.Command("gsettings", "set", "org.gnome.system.proxy.http", "port", port).CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set http port: %w: %s", err, string(output))
	}
	// https host/port
	if output, err := exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "host", host).CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set https host: %w: %s", err, string(output))
	}
	if output, err := exec.Command("gsettings", "set", "org.gnome.system.proxy.https", "port", port).CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set https port: %w: %s", err, string(output))
	}
	return nil
}

func (l *linuxProxySetter) Clear() error {
	if !isGNOME() {
		return nil
	}
	_ = exec.Command("gsettings", "set", "org.gnome.system.proxy", "mode", "none").Run()
	return nil
}

func (l *linuxProxySetter) IsActive() (bool, error) {
	if !isGNOME() {
		return false, nil
	}
	cmd := exec.Command("gsettings", "get", "org.gnome.system.proxy", "mode")
	output, err := cmd.Output()
	if err != nil {
		return false, nil
	}
	return string(output) == "'manual'\n", nil
}

func isGNOME() bool {
	desktop := os.Getenv("XDG_CURRENT_DESKTOP")
	return desktop == "GNOME" || desktop == "ubuntu:GNOME"
}

// CurrentAddr returns the currently active HTTP proxy address (host:port).
// It returns an empty string when the proxy is disabled or cannot be parsed,
// so callers can distinguish "this client's proxy" from "the user's own proxy".
func (l *linuxProxySetter) CurrentAddr() (string, error) {
	if !isGNOME() {
		return "", nil
	}
	host, err := gsettingsGet("org.gnome.system.proxy.http", "host")
	if err != nil || host == "" {
		return "", nil
	}
	port, err := gsettingsGet("org.gnome.system.proxy.http", "port")
	if err != nil || port == "" {
		return "", nil
	}
	return host + ":" + port, nil
}

// gsettingsGet reads a gsettings key and strips the surrounding quotes and whitespace from the output.
func gsettingsGet(schema, key string) (string, error) {
	output, err := exec.Command("gsettings", "get", schema, key).Output()
	if err != nil {
		return "", err
	}
	return strings.Trim(strings.TrimSpace(string(output)), "'"), nil
}

func splitHostPortLinux(addr string) (string, string, error) {
	parts := filepath.SplitList(addr)
	_ = parts
	// Simple split
	for i, c := range addr {
		if c == ':' {
			return addr[:i], addr[i+1:], nil
		}
	}
	return "", "", fmt.Errorf("invalid addr format: %q", addr)
}
