package toolsetup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testOptions(t *testing.T) Options {
	t.Helper()
	return Options{
		HomeDir:     t.TempDir(),
		GatewayRoot: "http://127.0.0.1:4318",
		Token:       "gw-secret-token",
		Model:       "gpt-4o-mini",
	}
}

func TestSnippetUsesRootForClaude(t *testing.T) {
	opts := testOptions(t)
	display, err := Snippet(ToolClaudeCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(display, `"http://127.0.0.1:4318"`) || strings.Contains(display, "/v1") {
		t.Fatalf("claude snippet must use the gateway root without /v1:\n%s", display)
	}
	if strings.Contains(display, opts.Token) {
		t.Fatal("display snippet must not contain the real token")
	}
	if !strings.Contains(display, PlaceholderToken) {
		t.Fatal("display snippet must contain the placeholder token")
	}

	real, err := SnippetWithToken(ToolClaudeCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(real, opts.Token) {
		t.Fatal("copy snippet must contain the real token")
	}
}

func TestOpenCodeAndCodexUseV1BaseURL(t *testing.T) {
	opts := testOptions(t)
	oc, err := SnippetWithToken(ToolOpenCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(oc, `"http://127.0.0.1:4318/v1"`) {
		t.Fatalf("opencode baseURL must end with /v1:\n%s", oc)
	}
	codex, err := SnippetWithToken(ToolCodex, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(codex, `base_url = "http://127.0.0.1:4318/v1"`) {
		t.Fatalf("codex base_url must end with /v1:\n%s", codex)
	}
	if strings.Contains(codex, opts.Token) {
		t.Fatal("codex config should reference env_key instead of embedding the token")
	}
}

func TestApplyClaudeMergesAndReverts(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\n  \"theme\": \"dark\"\n}\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Apply(ToolClaudeCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Connected || st.Drifted {
		t.Fatalf("unexpected status after apply: %+v", st)
	}

	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), `"theme": "dark"`) {
		t.Fatal("existing fields must be preserved")
	}
	if !strings.Contains(string(updated), opts.GatewayRoot) || !strings.Contains(string(updated), opts.Token) {
		t.Fatal("gateway settings missing from merged config")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Fatalf("config with token must be 0600, got %o", info.Mode().Perm())
		}
	}

	if err := Revert(ToolClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatalf("revert must restore the exact original bytes:\n%s", restored)
	}
	if _, err := os.Stat(path + backupSuffix); !os.IsNotExist(err) {
		t.Fatal("backup should be removed after revert")
	}
}

func TestApplyOpenCodePreservesOtherProviders(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{"provider":{"anthropic":{"npm":"@ai-sdk/anthropic"},"seasagi":{"name":"old"}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolOpenCode, opts); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(updated)
	for _, want := range []string{"@ai-sdk/anthropic", "@ai-sdk/openai-compatible", "http://127.0.0.1:4318/v1", opts.Token} {
		if !strings.Contains(body, want) {
			t.Fatalf("merged opencode config missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `"old"`) {
		t.Fatal("existing seasagi provider block should be replaced")
	}
}

func TestCodexApplyIsIdempotent(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "approval_policy = \"on-request\"\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolCodex, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolCodex, opts); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(updated)
	if strings.Count(body, blockStart) != 1 || strings.Count(body, blockEnd) != 1 {
		t.Fatalf("managed block must appear exactly once:\n%s", body)
	}
	if !strings.Contains(body, `approval_policy = "on-request"`) {
		t.Fatal("unrelated user settings must be preserved")
	}
	if err := Revert(ToolCodex, opts); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != original {
		t.Fatalf("revert must restore the original toml:\n%s", restored)
	}
}

func TestCodexRejectsTopLevelModelConflict(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "model = \"o3\"\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Apply(ToolCodex, opts)
	if !errors.Is(err, ErrConflictingConfig) {
		t.Fatalf("want ErrConflictingConfig, got %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Fatal("conflicting config must not be modified")
	}
}

func TestDriftBlocksRevert(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".claude", "settings.json")
	if _, err := Apply(ToolClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"user":"edit"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := Inspect(ToolClaudeCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Drifted {
		t.Fatalf("expected drift after manual edit: %+v", st)
	}
	if err := Revert(ToolClaudeCode, opts); !errors.Is(err, ErrConcurrentModification) {
		t.Fatalf("want ErrConcurrentModification, got %v", err)
	}
}

func TestApplyCreatesMissingConfigAndRevertDeletesIt(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".config", "opencode", "opencode.json")

	st, err := Apply(ToolOpenCode, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Exists || !st.Connected {
		t.Fatalf("expected created config: %+v", st)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := Revert(ToolOpenCode, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("revert should delete a config that did not exist before")
	}
}

func TestApplyRejectsInvalidJSONWithoutTouchingFile(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("{not json")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolClaudeCode, opts); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("want ErrInvalidConfig, got %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) {
		t.Fatal("invalid config must not be modified")
	}
}

func TestGatewayRootRejectsV1Suffix(t *testing.T) {
	opts := testOptions(t)
	opts.GatewayRoot = "http://127.0.0.1:4318/v1"
	if _, err := Inspect(ToolClaudeCode, opts); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("want ErrInvalidOptions, got %v", err)
	}
}

func TestRevertWithoutApplyFails(t *testing.T) {
	opts := testOptions(t)
	if err := Revert(ToolCodex, opts); !errors.Is(err, ErrBackupMissing) {
		t.Fatalf("want ErrBackupMissing, got %v", err)
	}
}

func TestToolMatrix(t *testing.T) {
	opts := testOptions(t)
	all := Tools()
	if len(all) != 12 {
		t.Fatalf("want 12 tools, got %d", len(all))
	}
	guided := map[Tool]bool{ToolCursor: true, ToolTrae: true, ToolCline: true, ToolQoder: true, ToolFreebuff: true}
	for _, tool := range all {
		st, err := Inspect(tool, opts)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if st.Writable == guided[tool] {
			t.Fatalf("%s: writable=%v", tool, st.Writable)
		}
	}
}

func TestGuidedToolsRejectApply(t *testing.T) {
	opts := testOptions(t)
	for _, tool := range []Tool{ToolCursor, ToolTrae, ToolCline, ToolQoder, ToolFreebuff} {
		if _, err := Apply(tool, opts); !errors.Is(err, ErrGuidedOnly) {
			t.Fatalf("%s: want ErrGuidedOnly, got %v", tool, err)
		}
		snippet, err := SnippetWithToken(tool, opts)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if !strings.Contains(snippet, opts.GatewayRoot+"/v1") || !strings.Contains(snippet, opts.Token) {
			t.Fatalf("%s: snippet missing endpoint/token:\n%s", tool, snippet)
		}
	}
}

func TestCopilotApplyMergesAndReverts(t *testing.T) {
	opts := testOptions(t)
	path, err := resolvePath(ToolCopilot, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `[{"name":"Other","vendor":"customendpoint","models":[]}]`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Apply(ToolCopilot, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.EnvSnippet, opts.GatewayRoot+"/v1") {
		t.Fatalf("copilot CLI env missing root: %s", st.EnvSnippet)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(updated)
	for _, want := range []string{"Other", "SeasAGI", opts.Token, opts.GatewayRoot + "/v1/chat/completions"} {
		if !strings.Contains(body, want) {
			t.Fatalf("copilot config missing %q:\n%s", want, body)
		}
	}
	if err := Revert(ToolCopilot, opts); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != original {
		t.Fatalf("copilot revert must restore original:\n%s", restored)
	}
}

func TestHermesReplacesSimpleModelBlock(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "model:\n  provider: \"other\"\n  default: \"x\"\nother: 1\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolHermes, opts); err != nil {
		t.Fatal(err)
	}
	updated, _ := os.ReadFile(path)
	body := string(updated)
	if strings.Count(body, "model:") != 1 {
		t.Fatalf("hermes must keep a single model block:\n%s", body)
	}
	for _, want := range []string{"openai-api", opts.GatewayRoot + "/v1", opts.Token, "other: 1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hermes config missing %q:\n%s", want, body)
		}
	}
	if err := Revert(ToolHermes, opts); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != original {
		t.Fatalf("hermes revert must restore original:\n%s", restored)
	}
}

func TestHermesRejectsComplexModelBlock(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "model:\n  routes:\n    - a\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolHermes, opts); !errors.Is(err, ErrConflictingConfig) {
		t.Fatalf("want ErrConflictingConfig, got %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Fatal("complex hermes model block must not be modified")
	}
}

func TestOpenClawMergePreservesProviders(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".openclaw", "openclaw.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{"models":{"providers":{"openai":{"apiKey":"keep"}}},"agents":{"defaults":{"model":{"primary":"openai/gpt-5"}}}}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolOpenClaw, opts); err != nil {
		t.Fatal(err)
	}
	updated, _ := os.ReadFile(path)
	body := string(updated)
	for _, want := range []string{"keep", "seasagi", "openai-completions", opts.Token, "openai/gpt-5"} {
		if !strings.Contains(body, want) {
			t.Fatalf("openclaw config missing %q:\n%s", want, body)
		}
	}
}

func TestWorkBuddyAppendsEntry(t *testing.T) {
	opts := testOptions(t)
	path := filepath.Join(opts.HomeDir, ".workbuddy-ai", "models.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	original := `{"models":[{"id":"keep","url":"http://x/v1/chat/completions"}]}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolWorkBuddy, opts); err != nil {
		t.Fatal(err)
	}
	updated, _ := os.ReadFile(path)
	body := string(updated)
	for _, want := range []string{"keep", "seasagi-", opts.GatewayRoot + "/v1/chat/completions", opts.Token} {
		if !strings.Contains(body, want) {
			t.Fatalf("workbuddy config missing %q:\n%s", want, body)
		}
	}
	if _, err := Apply(ToolWorkBuddy, opts); err != nil {
		t.Fatal(err)
	}
	updated, _ = os.ReadFile(path)
	if strings.Count(string(updated), "seasagi-") != 1 {
		t.Fatalf("workbuddy re-apply must not duplicate entry:\n%s", updated)
	}
}
