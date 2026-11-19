package mitm

import (
	"os"
	"runtime"
	"strings"
)

// EnvHint returns the proxy environment variable set/unset commands for the current shell environment.
type EnvHint struct {
	Shell      string `json:"shell"`
	ExportCmds string `json:"export_cmds"`
	UnsetCmds  string `json:"unset_cmds"`
}

// DetectShellEnv detects the current shell type from the SHELL environment variable and returns the corresponding export/unset commands.
func DetectShellEnv(proxyAddr string) EnvHint {
	shell := detectShellType()

	switch shell {
	case "fish":
		return EnvHint{
			Shell:      "fish",
			ExportCmds: "set -x HTTP_PROXY " + proxyAddr + "; set -x HTTPS_PROXY " + proxyAddr,
			UnsetCmds:  "set -e HTTP_PROXY; set -e HTTPS_PROXY",
		}
	case "powershell":
		return EnvHint{
			Shell:      "powershell",
			ExportCmds: "$env:HTTP_PROXY='" + proxyAddr + "'; $env:HTTPS_PROXY='" + proxyAddr + "'",
			UnsetCmds:  "Remove-Item Env:HTTP_PROXY; Remove-Item Env:HTTPS_PROXY",
		}
	case "cmd":
		return EnvHint{
			Shell:      "cmd",
			ExportCmds: "set HTTP_PROXY=" + proxyAddr + " && set HTTPS_PROXY=" + proxyAddr,
			UnsetCmds:  "set HTTP_PROXY= && set HTTPS_PROXY=",
		}
	default: // bash, zsh, sh and other POSIX shells
		return EnvHint{
			Shell:      shell,
			ExportCmds: "export HTTP_PROXY=" + proxyAddr + " HTTPS_PROXY=" + proxyAddr,
			UnsetCmds:  "unset HTTP_PROXY HTTPS_PROXY",
		}
	}
}

// detectShellType returns the shell type string.
func detectShellType() string {
	if runtime.GOOS == "windows" {
		// On Windows, check whether this is PowerShell or cmd
		if _, ok := os.LookupEnv("PSModulePath"); ok {
			return "powershell"
		}
		return "cmd"
	}

	shellPath := os.Getenv("SHELL")
	if shellPath == "" {
		return "bash" // fall back to bash syntax
	}

	// Take the shell basename
	parts := strings.Split(shellPath, "/")
	shellName := parts[len(parts)-1]

	switch shellName {
	case "fish":
		return "fish"
	case "zsh":
		return "zsh"
	case "bash":
		return "bash"
	case "sh":
		return "sh"
	default:
		return "bash" // unknown shell falls back to bash syntax
	}
}
