package main

import (
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/toolsetup"
)

// codingToolOptions assembles the gateway coordinates used by the coding-tool
// setup page. The token is only filled by callers that actually write or copy.
func (a *App) codingToolOptions() toolsetup.Options {
	port := a.gatewaySvc.GetListenPort()
	if port <= 0 {
		port = a.configSvc.GetConfig().ListenPort
	}
	if port <= 0 {
		port = 4318
	}
	return toolsetup.Options{
		GatewayRoot: fmt.Sprintf("http://127.0.0.1:%d", port),
		Model:       a.codingToolModel(),
	}
}

// codingToolModel prefers a model that already exists in an enabled channel so
// the generated Codex/OpenCode config points at something the gateway can serve.
func (a *App) codingToolModel() string {
	channels, err := a.configSvc.ListChannels()
	if err == nil {
		for _, ch := range channels {
			if !ch.Enabled {
				continue
			}
			for _, model := range ch.Models {
				if model = strings.TrimSpace(model); model != "" {
					return model
				}
			}
		}
	}
	return toolsetup.DefaultModel
}

// GetCodingToolSetups returns the state of all supported tools. It never
// includes the plaintext gateway token.
func (a *App) GetCodingToolSetups() ([]toolsetup.Status, error) {
	return toolsetup.InspectAll(a.codingToolOptions())
}

// ApplyCodingToolSetup writes the tool configuration and keeps a restorable backup.
func (a *App) ApplyCodingToolSetup(tool string) (toolsetup.Status, error) {
	opts := a.codingToolOptions()
	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return toolsetup.Status{}, err
	}
	opts.Token = token
	return toolsetup.Apply(toolsetup.Tool(tool), opts)
}

// RevertCodingToolSetup restores the configuration captured by Apply.
func (a *App) RevertCodingToolSetup(tool string) error {
	return toolsetup.Revert(toolsetup.Tool(tool), a.codingToolOptions())
}

// RevertAllCodingToolSetups restores every connected tool at once and
// reports the per-tool outcome, so Settings can show exactly which files
// were restored and which were left untouched (for example after drift).
func (a *App) RevertAllCodingToolSetups() ([]toolsetup.RevertResult, error) {
	return toolsetup.RevertAll(a.codingToolOptions())
}

// CopyCodingToolSnippet writes the ready-to-paste snippet (with the real token)
// straight to the clipboard so the renderer never sees the credential (CL-S5).
func (a *App) CopyCodingToolSnippet(tool string) error {
	opts := a.codingToolOptions()
	token, err := a.localTokenStore.GetOrCreate()
	if err != nil {
		return err
	}
	opts.Token = token

	t := toolsetup.Tool(tool)
	text, err := toolsetup.SnippetWithToken(t, opts)
	if err != nil {
		return err
	}
	if t == toolsetup.ToolCodex {
		// Codex reads the token from env_key, so the copy also needs the export line.
		text += fmt.Sprintf("\n\nexport %s=%q", toolsetup.CodexEnvKey, token)
	}
	return runtime.ClipboardSetText(a.ctx, text)
}
