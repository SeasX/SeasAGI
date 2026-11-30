package network

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// 可测试性：把外部命令执行与 os.Executable 抽成包级函数变量，默认实现保持原行为，
// 测试中可替换为假实现并在 t.Cleanup 还原（不改变对外行为）。
var (
	commandOutput = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).Output()
	}
	commandCombinedOutput = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).CombinedOutput()
	}
	commandRun = func(name string, args ...string) error {
		return exec.Command(name, args...).Run()
	}
	osExecutable = os.Executable
)

func isSystemAwake() bool {
	out, err := commandOutput("pmset", "-g", "powerstate", "IODisplayWrangler")
	if err != nil {
		return true
	}
	state := strings.TrimSpace(string(out))
	return state != "0"
}

func captureNetworkID() string {
	out, err := commandOutput("networksetup", "-listallhardwareports")
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", len(out))
}

func SetAutoLaunch(enabled bool) error {
	home, _ := os.UserHomeDir()
	plistPath := filepath.Join(home, "Library", "LaunchAgents", "com.seasagi.desktop.plist")

	if enabled {
		exePath, err := osExecutable()
		if err != nil {
			return err
		}
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>com.seasagi.desktop</string>
    <key>ProgramArguments</key><array><string>%s</string></array>
    <key>RunAtLoad</key><true/>
</dict>
</plist>`, exePath)
		return os.WriteFile(plistPath, []byte(plist), 0644)
	}

	_ = os.Remove(plistPath)
	return nil
}
