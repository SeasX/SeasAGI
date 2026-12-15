package doctor

import (
	"os"
	"path/filepath"
	"testing"
)

func modePtr(m os.FileMode) *os.FileMode { return &m }

func TestRunWorstAggregation(t *testing.T) {
	good := Facts{
		MasterKeyExists:   true,
		MasterKeyMode:     0o600,
		KeychainDirMode:   modePtr(0o700),
		CAInstalled:       true,
		CATrusted:         true,
		TakeoverConnected: 2,
	}
	if rep := Run(good); rep.Worst != Pass {
		t.Fatalf("all-good facts worst = %q, results %+v", rep.Worst, rep.Results)
	}

	bad := good
	bad.MasterKeyMode = 0o644
	rep := Run(bad)
	if rep.Worst != Fail {
		t.Fatalf("world-readable master key worst = %q, want fail", rep.Worst)
	}
	for _, r := range rep.Results {
		if r.Name == "key_storage" && r.Status != Fail {
			t.Fatalf("key_storage = %q, want fail", r.Status)
		}
	}
}

func TestCheckCAAndTakeover(t *testing.T) {
	rep := Run(Facts{CAInstalled: true, CATrusted: false, TakeoverConnected: 3, TakeoverDrifted: 1, KeychainDirMode: modePtr(0o700)})
	byName := map[string]Status{}
	for _, r := range rep.Results {
		byName[r.Name] = r.Status
	}
	if byName["mitm_ca"] != Fail {
		t.Fatalf("mitm_ca = %q, want fail (installed but untrusted)", byName["mitm_ca"])
	}
	if byName["takeover_reversibility"] != Warn {
		t.Fatalf("takeover = %q, want warn (drifted)", byName["takeover_reversibility"])
	}
	if rep.Worst != Fail {
		t.Fatalf("worst = %q, want fail", rep.Worst)
	}
}

func TestLogSecretsFailNamesFiles(t *testing.T) {
	rep := Run(Facts{LogSecretFindings: []string{"requests.jsonl (2)"}, KeychainDirMode: modePtr(0o700)})
	for _, r := range rep.Results {
		if r.Name == "plaintext_secrets_in_logs" {
			if r.Status != Fail {
				t.Fatalf("status = %q, want fail", r.Status)
			}
			return
		}
	}
	t.Fatal("plaintext_secrets_in_logs result missing")
}

func TestScanFileForSecrets(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "log.jsonl")
	content := "{\"ok\":true}\n{\"note\":\"key sk-abcdefgh12345678 leaked\"}\n{\"ok\":true}\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := ScanFileForSecrets(p, 0)
	if err != nil || n != 1 {
		t.Fatalf("ScanFileForSecrets = %d, %v; want 1, nil", n, err)
	}
	if n, err := ScanFileForSecrets(filepath.Join(dir, "missing.jsonl"), 0); err != nil || n != 0 {
		t.Fatalf("missing file = %d, %v; want 0, nil", n, err)
	}
}
