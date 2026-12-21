package presets

// Mirror-drift guard (2026-12-21 review): the quick-add frontend
// table (frontend/src/utils/providerPresets.ts) is a hand-synced
// subset of buildDefaultPresets. This test fails when a shared
// row's base URL or starter models drift between the two, so the
// sync stops depending on a comment asking humans to keep it so.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// tsIDToGoID maps the frontend preset ids onto the backend ids
// for the rows both tables carry.
var tsIDToGoID = map[string]string{
	"openai":             "openai-official",
	"anthropic":          "anthropic-official",
	"gemini":             "google-official",
	"deepseek":           "deepseek-official",
	"cliproxyapi":        "cliproxyapi-local",
	"ccswitch":           "ccswitch-local",
	"glm-coding-plan":    "glm-coding-plan",
	"kimi-code":          "kimi-code",
	"minimax-token-plan": "minimax-token-plan",
	// Matched by base URL below (ids differ but rows correspond):
	"openrouter":  "",
	"groq":        "",
	"moonshot":    "",
	"zhipu":       "",
	"qwen":        "",
	"minimax":     "",
	"mistral":     "",
	"siliconflow": "",
}

var (
	tsRowRe    = regexp.MustCompile(`\{\s*id:\s*"([^"]+)",\s*label:\s*"[^"]*",\s*provider_type:\s*"[^"]*",\s*base_url:\s*"([^"]+)",\s*models:\s*\[([^\]]*)\]`)
	tsStringRe = regexp.MustCompile(`"([^"]+)"`)
)

type tsPresetRow struct {
	baseURL string
	models  []string
}

func parseTSPresets(t *testing.T) map[string]tsPresetRow {
	t.Helper()
	path := filepath.Join("..", "..", "frontend", "src", "utils", "providerPresets.ts")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read TS preset mirror: %v", err)
	}
	rows := map[string]tsPresetRow{}
	for _, m := range tsRowRe.FindAllStringSubmatch(string(raw), -1) {
		var models []string
		for _, sm := range tsStringRe.FindAllStringSubmatch(m[3], -1) {
			models = append(models, sm[1])
		}
		rows[m[1]] = tsPresetRow{baseURL: m[2], models: models}
	}
	if len(rows) < 10 {
		t.Fatalf("parsed only %d TS preset rows; the mirror format likely changed", len(rows))
	}
	return rows
}

func TestTSPresetMirrorMatchesBackend(t *testing.T) {
	tsRows := parseTSPresets(t)
	backend := map[string]ProviderPreset{}
	byURL := map[string]ProviderPreset{}
	for _, p := range buildDefaultPresets() {
		backend[p.Name] = p
		byURL[strings.TrimRight(p.BaseURL, "/")] = p
	}
	for tsID, row := range tsRows {
		var goPreset ProviderPreset
		var ok bool
		if goID := tsIDToGoID[tsID]; goID != "" {
			goPreset, ok = backend[goID]
			if !ok {
				t.Errorf("TS preset %q maps to missing backend preset %q", tsID, goID)
				continue
			}
		} else {
			goPreset, ok = byURL[strings.TrimRight(row.baseURL, "/")]
			if !ok {
				t.Errorf("TS preset %q (%s) has no backend row with that base URL", tsID, row.baseURL)
				continue
			}
		}
		if strings.TrimRight(goPreset.BaseURL, "/") != strings.TrimRight(row.baseURL, "/") {
			t.Errorf("preset %q: base URL drift — backend %q vs TS %q", tsID, goPreset.BaseURL, row.baseURL)
		}
		if strings.Join(goPreset.Models, ",") != strings.Join(row.models, ",") {
			t.Errorf("preset %q: models drift — backend %v vs TS %v", tsID, goPreset.Models, row.models)
		}
	}
}
