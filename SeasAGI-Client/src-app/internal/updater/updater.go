package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
)

// releaseCheckURL is a variable (not a const) only so tests can point it at an
// httptest server; production behavior is unchanged.
var releaseCheckURL = "https://api.github.com/repos/SeasX/seasagi/releases/latest"

const (
	checkInterval = 4 * time.Hour

	maxChecksumManifestSize = 1 << 20    // checksum manifest max 1MB
	maxDownloadSize         = 1 << 30    // installer max 1GB, to prevent filling the disk
	checksumAssetHint       = "checksum" // an asset name containing this keyword is treated as a SHA-256 manifest
	maxSignatureSize        = 1 << 10    // detached ed25519 signature file max 1KB
)

// Release-signing configuration (MAG-14). Signature verification is opt-in:
// when SEASAGI_UPDATE_PUBKEY is unset the updater keeps its legacy digest-only
// behavior unchanged.
const (
	updatePubKeyEnv         = "SEASAGI_UPDATE_PUBKEY"
	updateManifestURLEnv    = "SEASAGI_UPDATE_MANIFEST_URL"
	updateManifestSigURLEnv = "SEASAGI_UPDATE_MANIFEST_SIG_URL"
	updateAllowDowngradeEnv = "SEASAGI_UPDATE_ALLOW_DOWNGRADE"
)

type ReleaseInfo struct {
	TagName string `json:"tag_name"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		// Digest is computed by GitHub, formatted as "sha256:<hex>" (only available
		// in newer API versions).
		Digest string `json:"digest"`
	} `json:"assets"`
}

type UpdateStatus struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	ReleaseNotes   string `json:"release_notes"`
	DownloadURL    string `json:"download_url"`
	// The following fields are internal only and not exposed to the frontend.
	DownloadSHA256 string `json:"-"` // direct asset digest (GitHub digest)
	ChecksumURL    string `json:"-"` // SHA-256 manifest URL (fallback when no digest)
	AssetName      string `json:"-"`
}

func CheckUpdate() (map[string]interface{}, error) {
	status, err := checkForUpdate()
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"current_version": status.CurrentVersion,
		"latest_version":  status.LatestVersion,
		"has_update":      status.HasUpdate,
		"release_notes":   status.ReleaseNotes,
		"download_url":    status.DownloadURL,
	}, nil
}

func PerformUpdate() error {
	status, err := checkForUpdate()
	if err != nil {
		return fmt.Errorf("check update failed: %w", err)
	}
	if !status.HasUpdate {
		return fmt.Errorf("no update available")
	}

	if status.DownloadURL == "" {
		return openReleasesPage()
	}

	// Security: determine the expected SHA-256 first, then download. Abort right
	// away when there is no digest/manifest; never install an unverified installer
	// (a hijacked Release equals a persistence backdoor).
	expectedSHA, err := resolveExpectedSHA256(status)
	if err != nil {
		return err
	}

	// MAG-14: when a release-signing key is configured, the expected SHA-256
	// must come from a signed manifest and the version must not downgrade.
	expectedSHA, err = verifySignedRelease(status, expectedSHA)
	if err != nil {
		return err
	}

	dmgPath, err := downloadDMG(status.DownloadURL, expectedSHA)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(dmgPath)

	if err := installDMG(dmgPath); err != nil {
		return err
	}
	return nil
}

// resolveExpectedSHA256 prefers the GitHub asset digest, then falls back to
// fetching the SHA-256 manifest.
func resolveExpectedSHA256(status *UpdateStatus) (string, error) {
	if status.DownloadSHA256 != "" {
		return status.DownloadSHA256, nil
	}
	if status.ChecksumURL == "" {
		return "", fmt.Errorf("update aborted: release has no SHA-256 digest or checksum manifest")
	}
	manifest, err := fetchChecksumManifest(status.ChecksumURL)
	if err != nil {
		return "", fmt.Errorf("update aborted: fetch checksum manifest: %w", err)
	}
	name := status.AssetName
	if name == "" {
		name = pathBase(status.DownloadURL)
	}
	sum, ok := lookupChecksum(manifest, name)
	if !ok || sum == "" {
		return "", fmt.Errorf("update aborted: no SHA-256 entry for %s in checksum manifest", name)
	}
	return sum, nil
}

// fetchSignedRelease fetches the detached signed manifest payload and signature.
// It is a package variable so tests can inject in-memory payloads without
// network access or release-domain allowlisting.
var fetchSignedRelease = func(manifestURL, sigURL string) (payload, sig []byte, err error) {
	payload, err = fetchAllowedBytes(manifestURL, maxSignedManifestSize)
	if err != nil {
		return nil, nil, err
	}
	sig, err = fetchAllowedBytes(sigURL, maxSignatureSize)
	if err != nil {
		return nil, nil, err
	}
	return payload, sig, nil
}

func fetchAllowedBytes(rawURL string, limit int64) ([]byte, error) {
	if err := validateHTTPSURL(rawURL); err != nil {
		return nil, err
	}
	client := newSecureHTTPClient(30 * time.Second)
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("signed manifest returned status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// verifySignedRelease enforces the signed release manifest when a public key is
// configured (MAG-14). Without SEASAGI_UPDATE_PUBKEY it is a no-op and the
// legacy digest-only flow is preserved. With a key configured it fails closed:
// the manifest signature, artifact SHA-256 and non-downgrade rule are all
// enforced before any download happens.
func verifySignedRelease(status *UpdateStatus, expectedSHA string) (string, error) {
	rawKey := strings.TrimSpace(os.Getenv(updatePubKeyEnv))
	if rawKey == "" {
		return expectedSHA, nil
	}
	pubKey, err := parseEd25519PublicKey(rawKey)
	if err != nil {
		return "", err
	}
	manifestURL := strings.TrimSpace(os.Getenv(updateManifestURLEnv))
	sigURL := strings.TrimSpace(os.Getenv(updateManifestSigURLEnv))
	if manifestURL == "" || sigURL == "" {
		return "", fmt.Errorf("updater: %s is set but %s/%s is missing", updatePubKeyEnv, updateManifestURLEnv, updateManifestSigURLEnv)
	}

	payload, sigData, err := fetchSignedRelease(manifestURL, sigURL)
	if err != nil {
		return "", fmt.Errorf("update aborted: fetch signed manifest: %w", err)
	}
	sig, err := decodeSignature(sigData)
	if err != nil {
		return "", err
	}
	manifest, err := VerifyManifest(payload, sig, pubKey)
	if err != nil {
		return "", fmt.Errorf("update aborted: signed manifest verification failed: %w", err)
	}
	if err := EnsureNotDowngradeWithOverride(buildinfo.Version, manifest.Version, envBool(updateAllowDowngradeEnv)); err != nil {
		return "", fmt.Errorf("update aborted: %w", err)
	}

	name := status.AssetName
	if name == "" && status.DownloadURL != "" {
		name = pathBase(status.DownloadURL)
	}
	var artifact *Artifact
	for i := range manifest.Artifacts {
		if manifest.Artifacts[i].Name == name {
			artifact = &manifest.Artifacts[i]
			break
		}
	}
	if artifact == nil {
		return "", fmt.Errorf("update aborted: signed manifest %s has no artifact %q", manifest.Version, name)
	}
	if expectedSHA != "" && !strings.EqualFold(expectedSHA, artifact.SHA256) {
		return "", fmt.Errorf("update aborted: signed manifest SHA-256 %s disagrees with release digest %s", artifact.SHA256, expectedSHA)
	}
	return artifact.SHA256, nil
}

func parseEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == ed25519.PublicKeySize {
		return ed25519.PublicKey(decoded), nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == ed25519.PublicKeySize {
			return ed25519.PublicKey(decoded), nil
		}
	}
	return nil, fmt.Errorf("updater: %s must be a %d-byte ed25519 key (hex or base64)", updatePubKeyEnv, ed25519.PublicKeySize)
}

func decodeSignature(data []byte) ([]byte, error) {
	raw := strings.TrimSpace(string(data))
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == ed25519.SignatureSize {
		return decoded, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == ed25519.SignatureSize {
			return decoded, nil
		}
	}
	return nil, fmt.Errorf("updater: signed manifest signature must be %d bytes (hex or base64)", ed25519.SignatureSize)
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func checkForUpdate() (*UpdateStatus, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest(http.MethodGet, releaseCheckURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github API returned status %d", resp.StatusCode)
	}

	var release ReleaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxChecksumManifestSize)).Decode(&release); err != nil {
		return nil, err
	}

	latestVersion := strings.TrimPrefix(release.TagName, "v")
	hasUpdate := versionGreaterThan(latestVersion, buildinfo.Version)

	status := &UpdateStatus{
		CurrentVersion: buildinfo.Version,
		LatestVersion:  latestVersion,
		HasUpdate:      hasUpdate,
		ReleaseNotes:   release.Body,
	}
	if !hasUpdate {
		return status, nil
	}

	suffix := fmt.Sprintf("%s-%s.dmg", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "darwin" && (runtime.GOARCH == "arm64" || runtime.GOARCH == "amd64") {
		suffix = "macos.dmg"
	}
	checksumURL := ""
	for _, asset := range release.Assets {
		nameLower := strings.ToLower(asset.Name)
		if checksumURL == "" && (strings.Contains(nameLower, checksumAssetHint) ||
			nameLower == "sha256sums" || nameLower == "sha256sums.txt" || nameLower == "checksums.txt") {
			checksumURL = asset.BrowserDownloadURL
			continue
		}
		if status.DownloadURL == "" && (strings.HasSuffix(asset.Name, suffix) || strings.HasSuffix(asset.Name, ".dmg")) {
			status.DownloadURL = asset.BrowserDownloadURL
			status.AssetName = asset.Name
			status.DownloadSHA256 = parseDigest(asset.Digest)
		}
	}
	if status.DownloadURL == "" {
		status.DownloadURL = release.HTMLURL
		status.AssetName = ""
	}
	status.ChecksumURL = checksumURL
	return status, nil
}

func parseDigest(digest string) string {
	digest = strings.TrimSpace(digest)
	if strings.HasPrefix(strings.ToLower(digest), "sha256:") {
		return strings.ToLower(strings.TrimPrefix(digest, "sha256:"))
	}
	return ""
}

func versionGreaterThan(a, b string) bool {
	aParts := parseVersion(a)
	bParts := parseVersion(b)
	for i := 0; i < 3; i++ {
		if aParts[i] > bParts[i] {
			return true
		}
		if aParts[i] < bParts[i] {
			return false
		}
	}
	return false
}

func parseVersion(v string) [3]int {
	var parts [3]int
	v = strings.TrimPrefix(v, "v")
	for i, s := range strings.SplitN(v, ".", 3) {
		if i >= 3 {
			break
		}
		fmt.Sscanf(s, "%d", &parts[i])
	}
	return parts
}

func openReleasesPage() error {
	return exec.Command("open", "https://github.com/SeasX/seasagi/releases").Run()
}

// allowedUpdateHosts is the release-domain allowlist for the update pipeline,
// preventing an API response or redirect from directing the installer to an
// arbitrary host (CL-S11).
var allowedUpdateHosts = map[string]bool{
	"api.github.com":                true,
	"github.com":                    true,
	"objects.githubusercontent.com": true,
	"raw.githubusercontent.com":     true,
}

// validateHTTPSURL enforces that the download and manifest URLs use HTTPS and
// hit the release-domain allowlist, avoiding plaintext transport or domain
// substitution.
func validateHTTPSURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("refusing non-https url: %s", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("url has no host: %s", raw)
	}
	if !allowedUpdateHosts[strings.ToLower(u.Hostname())] {
		return fmt.Errorf("refusing untrusted release host: %s", u.Hostname())
	}
	return nil
}

// newSecureHTTPClient is a package variable so tests can inject a client that
// trusts an httptest TLS certificate; production behavior is unchanged.
var newSecureHTTPClient = func(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Re-validate the scheme and release domain on every hop, preventing a
			// 30x from directing the download to a non-allowlisted host.
			return validateHTTPSURL(req.URL.String())
		},
	}
}

func fetchChecksumManifest(rawURL string) (map[string]string, error) {
	if err := validateHTTPSURL(rawURL); err != nil {
		return nil, err
	}
	client := newSecureHTTPClient(30 * time.Second)
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checksum manifest returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumManifestSize))
	if err != nil {
		return nil, err
	}
	manifest := parseChecksumManifest(data)
	if len(manifest) == 0 {
		return nil, fmt.Errorf("checksum manifest is empty or malformed")
	}
	return manifest, nil
}

// parseChecksumManifest parses common SHA-256 manifest formats:
//
//	<hex>  <filename>
//	<hex> *<filename>
//	SHA256 (<filename>) = <hex>
func parseChecksumManifest(data []byte) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "SHA256 (") {
			if idx := strings.Index(line, ") = "); idx > len("SHA256 (") {
				name := strings.TrimSpace(line[len("SHA256 ("):idx])
				sum := strings.ToLower(strings.TrimSpace(line[idx+len(") = "):]))
				if isHexSHA256(sum) && name != "" {
					result[pathBase(name)] = sum
				}
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !isHexSHA256(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		if name != "" {
			result[pathBase(name)] = sum
		}
	}
	return result
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func lookupChecksum(manifest map[string]string, name string) (string, bool) {
	if sum, ok := manifest[name]; ok {
		return sum, true
	}
	base := pathBase(name)
	if sum, ok := manifest[base]; ok {
		return sum, true
	}
	// The path in the manifest may differ from the asset URL prefix; match by file name uniformly.
	for key, sum := range manifest {
		if pathBase(key) == base {
			return sum, true
		}
	}
	return "", false
}

func pathBase(p string) string {
	return filepath.Base(strings.SplitN(p, "?", 2)[0])
}

// downloadDMG downloads the installer to a temp file (0600), computing SHA-256
// as it streams, and deleting it on verification failure.
func downloadDMG(rawURL, expectedSHA256 string) (string, error) {
	if err := validateHTTPSURL(rawURL); err != nil {
		return "", err
	}
	if !isHexSHA256(strings.ToLower(expectedSHA256)) {
		return "", fmt.Errorf("refusing download without a valid SHA-256 checksum")
	}

	f, err := os.CreateTemp("", "SeasAGI-update-*.dmg")
	if err != nil {
		return "", err
	}
	dmgPath := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(dmgPath)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return "", err
	}

	client := newSecureHTTPClient(5 * time.Minute)
	resp, err := client.Get(rawURL)
	if err != nil {
		cleanup()
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cleanup()
		return "", fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	hasher := sha256.New()
	limitedReader := io.LimitReader(resp.Body, maxDownloadSize+1)
	written, err := io.Copy(io.MultiWriter(f, hasher), limitedReader)
	if err != nil {
		cleanup()
		return "", err
	}
	if written > maxDownloadSize {
		cleanup()
		return "", fmt.Errorf("download exceeds maximum allowed size")
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dmgPath)
		return "", err
	}

	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, expectedSHA256) {
		_ = os.Remove(dmgPath)
		return "", fmt.Errorf("SHA-256 mismatch: expected %s, got %s", expectedSHA256, got)
	}
	return dmgPath, nil
}

func installDMG(dmgPath string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("automatic installation is only supported on macOS")
	}

	mountPoint, err := os.MkdirTemp("", "seasagi-update-mount-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(mountPoint)

	exec.Command("hdiutil", "detach", mountPoint, "-quiet").Run()
	// Mount read-only and without browsing, to narrow the window for replacement
	// between verification and copy (CL-S11).
	if err := exec.Command("hdiutil", "attach", dmgPath, "-mountpoint", mountPoint, "-readonly", "-nobrowse", "-noautoopen", "-quiet").Run(); err != nil {
		return fmt.Errorf("mount DMG failed: %w", err)
	}
	defer exec.Command("hdiutil", "detach", mountPoint, "-quiet").Run()

	appSource := filepath.Join(mountPoint, "SeasAGI.app")
	if _, err := os.Stat(appSource); os.IsNotExist(err) {
		appSource = ""
		entries, _ := os.ReadDir(mountPoint)
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".app") {
				appSource = filepath.Join(mountPoint, entry.Name())
				break
			}
		}
		if appSource == "" {
			return fmt.Errorf("no .app bundle found in DMG")
		}
	}

	// Security: verify code signature and Gatekeeper assessment before installing;
	// if either fails, nothing is written to disk.
	if err := verifyAppSignature(appSource); err != nil {
		return err
	}

	homeDir, _ := os.UserHomeDir()
	appDest := filepath.Join(homeDir, "Applications", "SeasAGI.app")
	if err := installAppWithRollback(appSource, appDest); err != nil {
		return err
	}
	return nil
}

// verifyAppSignature uses codesign and spctl to verify signature/notarization status.
func verifyAppSignature(appPath string) error {
	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", "--verbose=2", appPath).CombinedOutput(); err != nil {
		return fmt.Errorf("codesign verification failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	if out, err := exec.Command("spctl", "--assess", "--type", "execute", "--verbose=4", appPath).CombinedOutput(); err != nil {
		return fmt.Errorf("Gatekeeper assessment failed: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// installAppWithRollback replaces the app using a "backup → copy → rollback on
// failure" approach.
func installAppWithRollback(appSource, appDest string) error {
	backup := ""
	if _, err := os.Stat(appDest); err == nil {
		backup = fmt.Sprintf("%s.bak-%d", appDest, time.Now().UnixNano())
		if err := os.Rename(appDest, backup); err != nil {
			return fmt.Errorf("backup existing app failed: %w", err)
		}
	}

	if err := os.MkdirAll(filepath.Dir(appDest), 0o755); err != nil {
		restoreApp(backup, appDest)
		return fmt.Errorf("create applications dir failed: %w", err)
	}
	if err := exec.Command("cp", "-R", appSource, appDest).Run(); err != nil {
		_ = os.RemoveAll(appDest)
		restoreApp(backup, appDest)
		return fmt.Errorf("copy new app failed: %w", err)
	}
	if _, err := os.Stat(appDest); err != nil {
		_ = os.RemoveAll(appDest)
		restoreApp(backup, appDest)
		return fmt.Errorf("installed app not found after copy: %w", err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func restoreApp(backup, appDest string) {
	if backup == "" {
		return
	}
	_ = os.RemoveAll(appDest)
	_ = os.Rename(backup, appDest)
}

func StartPeriodicCheck(onUpdateAvailable func(status UpdateStatus)) {
	ticker := time.NewTicker(checkInterval)
	go func() {
		for range ticker.C {
			status, err := checkForUpdate()
			if err != nil || !status.HasUpdate {
				continue
			}
			if onUpdateAvailable != nil {
				onUpdateAvailable(*status)
			}
		}
	}()
}
