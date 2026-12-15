package toolsetup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resultFor(t *testing.T, results []RevertResult, tool Tool) RevertResult {
	t.Helper()
	for _, r := range results {
		if r.Tool == tool {
			return r
		}
	}
	t.Fatalf("no result for tool %s in %+v", tool, results)
	return RevertResult{}
}

// RevertAll must restore every connected tool so the files are byte-identical
// to what they were before Apply.
func TestRevertAllRestoresEveryConnectedTool(t *testing.T) {
	opts := testOptions(t)

	claudePath := filepath.Join(opts.HomeDir, ".claude", "settings.json")
	claudeOriginal := []byte("{\n  \"theme\": \"dark\"\n}\n")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, claudeOriginal, 0o644); err != nil {
		t.Fatal(err)
	}

	opencodePath := filepath.Join(opts.HomeDir, ".config", "opencode", "opencode.json")
	opencodeOriginal := []byte("{\n  \"$schema\": \"https://opencode.ai/config.json\"\n}\n")
	if err := os.MkdirAll(filepath.Dir(opencodePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opencodePath, opencodeOriginal, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolOpenCode, opts); err != nil {
		t.Fatal(err)
	}

	results, err := RevertAll(opts)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		tool     Tool
		path     string
		original []byte
	}{
		{ToolClaudeCode, claudePath, claudeOriginal},
		{ToolOpenCode, opencodePath, opencodeOriginal},
	} {
		res := resultFor(t, results, tc.tool)
		if !res.Reverted || res.Error != "" {
			t.Fatalf("%s should be reverted cleanly, got %+v", tc.tool, res)
		}
		got, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(tc.original) {
			t.Fatalf("%s config not restored byte-identically:\n got: %q\nwant: %q", tc.tool, got, tc.original)
		}
	}

	// A writable tool that was never connected is reported as skipped.
	if res := resultFor(t, results, ToolCodex); !res.Skipped {
		t.Fatalf("codex should be skipped, got %+v", res)
	}
	// Guided tools are not part of a RevertAll run at all.
	for _, r := range results {
		if !isWritable(r.Tool) {
			t.Fatalf("guided tool %s must not appear in RevertAll results", r.Tool)
		}
	}
}

// A drifted file must be reported with its error and left untouched, while
// the remaining tools still revert.
func TestRevertAllContinuesPastDriftedTool(t *testing.T) {
	opts := testOptions(t)

	claudePath := filepath.Join(opts.HomeDir, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodePath := filepath.Join(opts.HomeDir, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(opencodePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opencodePath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(ToolClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(ToolOpenCode, opts); err != nil {
		t.Fatal(err)
	}

	// The user edits the OpenCode config after Apply: Revert must refuse.
	drifted := []byte("{\n  \"user\": \"edit\"\n}\n")
	if err := os.WriteFile(opencodePath, drifted, 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := RevertAll(opts)
	if err != nil {
		t.Fatal(err)
	}

	if res := resultFor(t, results, ToolClaudeCode); !res.Reverted {
		t.Fatalf("claude should still revert, got %+v", res)
	}
	res := resultFor(t, results, ToolOpenCode)
	if res.Reverted || res.Error == "" {
		t.Fatalf("opencode should report an error, got %+v", res)
	}
	if !strings.Contains(res.Error, ErrConcurrentModification.Error()) {
		t.Fatalf("opencode error should be the concurrent-modification guard, got %q", res.Error)
	}
	got, err := os.ReadFile(opencodePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(drifted) {
		t.Fatalf("drifted file must be left untouched, got %q", got)
	}
}

// A config that Apply created from scratch is removed again by RevertAll.
func TestRevertAllDeletesCreatedConfig(t *testing.T) {
	opts := testOptions(t)
	claudePath := filepath.Join(opts.HomeDir, ".claude", "settings.json")

	if _, err := Apply(ToolClaudeCode, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(claudePath); err != nil {
		t.Fatalf("config should exist after Apply: %v", err)
	}

	results, err := RevertAll(opts)
	if err != nil {
		t.Fatal(err)
	}
	if res := resultFor(t, results, ToolClaudeCode); !res.Reverted {
		t.Fatalf("claude should be reverted, got %+v", res)
	}
	if _, err := os.Stat(claudePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created config should be deleted, stat err = %v", err)
	}
}

// With nothing connected, every writable tool is skipped and nothing errors.
func TestRevertAllWithNothingConnected(t *testing.T) {
	opts := testOptions(t)

	results, err := RevertAll(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 {
		t.Fatal("expected one result per writable tool")
	}
	for _, r := range results {
		if !r.Skipped || r.Reverted || r.Error != "" {
			t.Fatalf("expected a clean skip, got %+v", r)
		}
	}
}
