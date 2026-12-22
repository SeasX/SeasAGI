// Package doctor is the client's config/security self-audit: a small set
// of rules-based checks over the local installation — key storage, MITM
// CA state, file permissions, plaintext secrets in logs, and takeover
// reversibility. It follows the self-audit pattern: the tool inspects
// its own configuration the way an external scanner would, and reports
// plainly, including when a check cannot run.
//
// Checks are pure functions of a Facts snapshot so they can be tested
// without touching a real home directory; the App layer collects facts.
package doctor

import (
	"bufio"
	"os"
	"regexp"
	"strings"
)

// Status is a check outcome.
type Status string

const (
	Pass Status = "pass"
	Warn Status = "warn"
	Fail Status = "fail"
)

// Result is one check's outcome.
type Result struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
}

// Report is a full doctor run.
type Report struct {
	Results []Result `json:"results"`
	Worst   Status   `json:"worst"` // fail > warn > pass
}

// Facts is the snapshot the checks evaluate. A nil pointer means "not
// applicable / could not be determined" and yields a warn with the
// reason, never a silent pass.
type Facts struct {
	// MasterKeyExists reports whether the file-based master key exists
	// (false on OS-keychain platforms). MasterKeyMode is its file mode.
	MasterKeyExists bool
	MasterKeyMode   os.FileMode
	// KeychainDirMode is the mode of the credential storage directory.
	KeychainDirMode *os.FileMode
	// CAInstalled / CATrusted mirror the MITM manager status.
	CAInstalled bool
	CATrusted   bool
	// LogSecretFindings lists log file base names containing
	// credential-like material, with counts, e.g. "requests.jsonl (2)".
	LogSecretFindings []string
	// TakeoverConnected / TakeoverDrifted count one-click-setup tools.
	TakeoverConnected int
	TakeoverDrifted   int
}

// Run evaluates every check against the facts.
func Run(f Facts) Report {
	results := []Result{
		checkMasterKey(f),
		checkKeychainDir(f),
		checkCA(f),
		checkLogSecrets(f),
		checkTakeover(f),
	}
	worst := Pass
	for _, r := range results {
		if r.Status == Fail {
			worst = Fail
		} else if r.Status == Warn && worst == Pass {
			worst = Warn
		}
	}
	return Report{Results: results, Worst: worst}
}

func checkMasterKey(f Facts) Result {
	if !f.MasterKeyExists {
		return Result{"key_storage", Pass, "no file-based master key (OS keychain in use, or none created yet)"}
	}
	if f.MasterKeyMode.Perm() != 0o600 {
		return Result{"key_storage", Fail, "master key file permissions are " + f.MasterKeyMode.Perm().String() + ", want 0600 — anyone with file access can decrypt stored credentials"}
	}
	return Result{"key_storage", Pass, "file-based master key is 0600"}
}

func checkKeychainDir(f Facts) Result {
	if f.KeychainDirMode == nil {
		return Result{"keychain_dir_permissions", Warn, "credential storage directory not found — cannot verify its permissions"}
	}
	if perm := f.KeychainDirMode.Perm(); perm&0o077 != 0 {
		return Result{"keychain_dir_permissions", Warn, "credential storage directory is " + perm.String() + " — group/other access should be off (0700)"}
	}
	return Result{"keychain_dir_permissions", Pass, "credential storage directory is owner-only"}
}

func checkCA(f Facts) Result {
	switch {
	case !f.CAInstalled:
		return Result{"mitm_ca", Pass, "local CA not installed (only needed for MITM takeover)"}
	case !f.CATrusted:
		return Result{"mitm_ca", Fail, "local CA is installed but not trusted — MITM takeover will break TLS for taken-over tools until it is trusted or removed"}
	default:
		return Result{"mitm_ca", Pass, "local CA installed and trusted"}
	}
}

func checkLogSecrets(f Facts) Result {
	if len(f.LogSecretFindings) > 0 {
		return Result{"plaintext_secrets_in_logs", Fail, "credential-like material found in log files: " + strings.Join(f.LogSecretFindings, ", ") + " — log redaction should have caught these before persistence"}
	}
	return Result{"plaintext_secrets_in_logs", Pass, "no credential-like material found in the request log"}
}

func checkTakeover(f Facts) Result {
	switch {
	case f.TakeoverConnected == 0:
		return Result{"takeover_reversibility", Pass, "no tools are taken over"}
	case f.TakeoverDrifted > 0:
		return Result{"takeover_reversibility", Warn, "some taken-over tool configs changed after takeover (drifted) — restore-all will refuse those until reviewed, so they cannot be reverted blindly"}
	default:
		return Result{"takeover_reversibility", Pass, "every taken-over tool has its original config backed up and unchanged"}
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{12,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`),
}

// ScanFileForSecrets counts lines of a file that carry credential-like
// material, scanning at most limitBytes. A missing file is (0, nil):
// nothing persisted, nothing leaked.
func ScanFileForSecrets(path string, limitBytes int64) (int, error) {
	fh, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	defer fh.Close()
	count := 0
	scanner := bufio.NewScanner(fh)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var read int64
	for scanner.Scan() {
		line := scanner.Bytes()
		read += int64(len(line)) + 1
		if limitBytes > 0 && read > limitBytes {
			break
		}
		for _, re := range secretPatterns {
			if re.Match(line) {
				count++
				break
			}
		}
	}
	return count, scanner.Err()
}
