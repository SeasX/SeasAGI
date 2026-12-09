package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
)

// setReleaseCheckURL points checkForUpdate at a test server and restores the
// production value afterwards.
func setReleaseCheckURL(t *testing.T, raw string) {
	t.Helper()
	prev := releaseCheckURL
	releaseCheckURL = raw
	t.Cleanup(func() { releaseCheckURL = prev })
}

// setBuildVersion overrides the running version for the duration of a test.
func setBuildVersion(t *testing.T, v string) {
	t.Helper()
	prev := buildinfo.Version
	buildinfo.Version = v
	t.Cleanup(func() { buildinfo.Version = prev })
}

// allowTestHost temporarily adds a test server host to the release allowlist.
func allowTestHost(t *testing.T, rawURL string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse test server url: %v", err)
	}
	host := strings.ToLower(u.Hostname())
	prev, had := allowedUpdateHosts[host]
	allowedUpdateHosts[host] = true
	t.Cleanup(func() {
		if had {
			allowedUpdateHosts[host] = prev
		} else {
			delete(allowedUpdateHosts, host)
		}
	})
}

// useInsecureTestClient swaps in a client that trusts httptest TLS certificates
// so downloadDMG/fetchChecksumManifest can run against a local TLS server.
func useInsecureTestClient(t *testing.T) {
	t.Helper()
	prev := newSecureHTTPClient
	newSecureHTTPClient = func(time.Duration) *http.Client {
		return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	}
	t.Cleanup(func() { newSecureHTTPClient = prev })
}

// newTLSUpdateServer starts a TLS test server and makes its host reachable by
// the secure client used in the download pipeline.
func newTLSUpdateServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	allowTestHost(t, srv.URL)
	useInsecureTestClient(t)
	return srv
}

func TestCheckForUpdateWithAssets(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	digest := strings.Repeat("A", 64)
	releaseJSON := fmt.Sprintf(`{"tag_name":"v2.0.0","body":"notes","html_url":"https://github.com/SeasX/seasagi/releases/tag/v2.0.0","assets":[`+
		`{"name":"SHA256SUMS","browser_download_url":"https://raw.githubusercontent.com/SeasX/seasagi/main/SHA256SUMS"},`+
		`{"name":"SeasAGI-macos.dmg","browser_download_url":"https://objects.githubusercontent.com/pkg.dmg","digest":"sha256:%s"}]}`, digest)
	var release ReleaseInfo
	if err := json.Unmarshal([]byte(releaseJSON), &release); err != nil {
		t.Fatalf("build release fixture: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept header = %q", got)
		}
		_ = json.NewEncoder(w).Encode(release)
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)

	status, err := checkForUpdate()
	if err != nil {
		t.Fatalf("checkForUpdate: %v", err)
	}
	if !status.HasUpdate || status.LatestVersion != "2.0.0" {
		t.Fatalf("status = %+v", status)
	}
	if status.DownloadURL != "https://objects.githubusercontent.com/pkg.dmg" || status.AssetName != "SeasAGI-macos.dmg" {
		t.Fatalf("download url/asset = %q/%q", status.DownloadURL, status.AssetName)
	}
	if status.DownloadSHA256 != strings.ToLower(digest) {
		t.Fatalf("digest = %q", status.DownloadSHA256)
	}
	if status.ChecksumURL != "https://raw.githubusercontent.com/SeasX/seasagi/main/SHA256SUMS" {
		t.Fatalf("checksum url = %q", status.ChecksumURL)
	}
	if status.ReleaseNotes != "notes" {
		t.Fatalf("notes = %q", status.ReleaseNotes)
	}
}

func TestCheckForUpdateNoUpdate(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v0.9.0"}`))
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)

	status, err := checkForUpdate()
	if err != nil {
		t.Fatalf("checkForUpdate: %v", err)
	}
	if status.HasUpdate || status.LatestVersion != "0.9.0" {
		t.Fatalf("status = %+v", status)
	}
}

// TestCheckForUpdateWithoutDownloadAsset exercises the HTML fallback when the
// release carries no matching installer, plus the ".dmg"/exact checksum hints.
func TestCheckForUpdateWithoutDownloadAsset(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","html_url":"https://github.com/SeasX/seasagi/releases/tag/v2.0.0","assets":[{"name":"notes.md","browser_download_url":"https://example.com/notes.md"}]}`))
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)

	status, err := checkForUpdate()
	if err != nil {
		t.Fatalf("checkForUpdate: %v", err)
	}
	if !status.HasUpdate {
		t.Fatal("expected update")
	}
	if status.DownloadURL != "https://github.com/SeasX/seasagi/releases/tag/v2.0.0" || status.AssetName != "" {
		t.Fatalf("fallback = %q/%q", status.DownloadURL, status.AssetName)
	}
}

func TestCheckForUpdatePlainDMGAndChecksumsTxt(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","assets":[` +
			`{"name":"checksums.txt","browser_download_url":"https://raw.githubusercontent.com/x/checksums.txt"},` +
			`{"name":"SeasAGI.dmg","browser_download_url":"https://objects.githubusercontent.com/SeasAGI.dmg"}]}`))
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)

	status, err := checkForUpdate()
	if err != nil {
		t.Fatalf("checkForUpdate: %v", err)
	}
	if status.DownloadURL != "https://objects.githubusercontent.com/SeasAGI.dmg" {
		t.Fatalf("download url = %q", status.DownloadURL)
	}
	if status.ChecksumURL != "https://raw.githubusercontent.com/x/checksums.txt" {
		t.Fatalf("checksum url = %q", status.ChecksumURL)
	}
}

func TestCheckForUpdateErrors(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
		if _, err := checkForUpdate(); err == nil {
			t.Fatal("non-200 must fail")
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("{not json"))
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
		if _, err := checkForUpdate(); err == nil {
			t.Fatal("malformed JSON must fail")
		}
	})

	t.Run("network error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closed := srv.URL
		srv.Close()
		setReleaseCheckURL(t, closed)
		if _, err := checkForUpdate(); err == nil {
			t.Fatal("connection refused must fail")
		}
	})

	t.Run("invalid request url", func(t *testing.T) {
		setReleaseCheckURL(t, "://bad-url")
		if _, err := checkForUpdate(); err == nil {
			t.Fatal("malformed url must fail request construction")
		}
	})
}

func TestCheckUpdateReturnsMap(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","html_url":"https://github.com/x/y"}`))
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)

	got, err := CheckUpdate()
	if err != nil {
		t.Fatalf("CheckUpdate: %v", err)
	}
	if got["current_version"] != "1.0.0" || got["latest_version"] != "2.0.0" || got["has_update"] != true {
		t.Fatalf("map = %+v", got)
	}
	if _, ok := got["download_url"]; !ok {
		t.Fatalf("map missing download_url: %+v", got)
	}
}

func TestCheckUpdatePropagatesError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	setReleaseCheckURL(t, srv.URL)
	if _, err := CheckUpdate(); err == nil {
		t.Fatal("CheckUpdate must surface check errors")
	}
}

func TestPerformUpdateErrors(t *testing.T) {
	setBuildVersion(t, "1.0.0")

	t.Run("check failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
		if err := PerformUpdate(); err == nil || !strings.Contains(err.Error(), "check update failed") {
			t.Fatalf("expected check failure, got %v", err)
		}
	})

	t.Run("no update", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.0"}`))
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
		if err := PerformUpdate(); err == nil || !strings.Contains(err.Error(), "no update available") {
			t.Fatalf("expected no update, got %v", err)
		}
	})

	t.Run("no checksum source", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","assets":[{"name":"SeasAGI.dmg","browser_download_url":"https://objects.githubusercontent.com/SeasAGI.dmg"}]}`))
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
		if err := PerformUpdate(); err == nil {
			t.Fatal("missing digest/manifest must abort")
		}
	})
}

func TestPerformUpdateDownloadAndInstallFailures(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	body := []byte("installer-bytes")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])

	t.Run("download non-200", func(t *testing.T) {
		tlsSrv := newTLSUpdateServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		releaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tag_name":"v2.0.0","assets":[{"name":"SeasAGI.dmg","browser_download_url":%q,"digest":"sha256:%s"}]}`, tlsSrv.URL+"/download", digest)
		}))
		t.Cleanup(releaseSrv.Close)
		setReleaseCheckURL(t, releaseSrv.URL)

		if err := PerformUpdate(); err == nil || !strings.Contains(err.Error(), "download failed") {
			t.Fatalf("expected download failure, got %v", err)
		}
	})

	t.Run("download succeeds then install fails", func(t *testing.T) {
		tlsSrv := newTLSUpdateServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		releaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tag_name":"v2.0.0","assets":[{"name":"SeasAGI.dmg","browser_download_url":%q,"digest":"sha256:%s"}]}`, tlsSrv.URL+"/download", digest)
		}))
		t.Cleanup(releaseSrv.Close)
		setReleaseCheckURL(t, releaseSrv.URL)

		if err := PerformUpdate(); err == nil {
			t.Fatal("expected installation to fail for a non-DMG payload")
		}
	})
}

func TestResolveExpectedSHA256FromManifest(t *testing.T) {
	sum := sha256.Sum256([]byte("payload"))
	hexSum := hex.EncodeToString(sum[:])

	mux := http.NewServeMux()
	mux.HandleFunc("/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  SeasAGI-macos.dmg\n", hexSum)
	})
	srv := newTLSUpdateServer(t, mux)

	got, err := resolveExpectedSHA256(&UpdateStatus{ChecksumURL: srv.URL + "/checksums.txt", AssetName: "SeasAGI-macos.dmg"})
	if err != nil || got != hexSum {
		t.Fatalf("resolve = (%q, %v)", got, err)
	}

	// AssetName empty: fall back to the base name of the download URL.
	got, err = resolveExpectedSHA256(&UpdateStatus{ChecksumURL: srv.URL + "/checksums.txt", DownloadURL: "https://objects.githubusercontent.com/pkg/SeasAGI-macos.dmg?v=1"})
	if err != nil || got != hexSum {
		t.Fatalf("resolve by url = (%q, %v)", got, err)
	}
}

func TestResolveExpectedSHA256ManifestErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/empty.txt", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/naming.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  other.dmg\n", strings.Repeat("a", 64))
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	srv := newTLSUpdateServer(t, mux)

	if _, err := resolveExpectedSHA256(&UpdateStatus{ChecksumURL: srv.URL + "/missing"}); err == nil {
		t.Fatal("non-200 manifest must fail")
	}
	if _, err := resolveExpectedSHA256(&UpdateStatus{ChecksumURL: srv.URL + "/empty.txt"}); err == nil {
		t.Fatal("empty manifest must fail")
	}
	if _, err := resolveExpectedSHA256(&UpdateStatus{ChecksumURL: srv.URL + "/naming.txt", AssetName: "SeasAGI-macos.dmg"}); err == nil {
		t.Fatal("manifest without the asset entry must fail")
	}
	if _, err := resolveExpectedSHA256(&UpdateStatus{ChecksumURL: "https://example.com/checksums.txt"}); err == nil {
		t.Fatal("untrusted manifest host must fail")
	}
}

func TestFetchChecksumManifestNetworkAndStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  a.dmg\n", strings.Repeat("b", 64))
	})
	srv := newTLSUpdateServer(t, mux)

	m, err := fetchChecksumManifest(srv.URL + "/ok")
	if err != nil || m["a.dmg"] != strings.Repeat("b", 64) {
		t.Fatalf("fetch = (%v, %v)", m, err)
	}

	// Network error: close the server first.
	closed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	allowTestHost(t, closed.URL)
	closedURL := closed.URL
	closed.Close()
	if _, err := fetchChecksumManifest(closedURL + "/ok"); err == nil {
		t.Fatal("connection error must fail")
	}
}

func TestFetchAllowedBytes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	})
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	srv := newTLSUpdateServer(t, mux)

	got, err := fetchAllowedBytes(srv.URL+"/ok", 64)
	if err != nil || string(got) != "payload" {
		t.Fatalf("fetchAllowedBytes = (%q, %v)", got, err)
	}
	if _, err := fetchAllowedBytes(srv.URL+"/bad", 64); err == nil {
		t.Fatal("non-200 must fail")
	}
	if _, err := fetchAllowedBytes("https://example.com/x", 64); err == nil {
		t.Fatal("untrusted host must fail")
	}

	closed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	allowTestHost(t, closed.URL)
	closedURL := closed.URL
	closed.Close()
	if _, err := fetchAllowedBytes(closedURL+"/x", 64); err == nil {
		t.Fatal("connection error must fail")
	}
}

func TestDownloadDMGSuccessAndMismatch(t *testing.T) {
	body := []byte("dmg-body")
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])

	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	srv := newTLSUpdateServer(t, mux)

	path, err := downloadDMG(srv.URL+"/file", good)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(body) {
		t.Fatalf("downloaded = (%q, %v)", data, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat downloaded file: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
		}
	}

	if _, err := downloadDMG(srv.URL+"/file", strings.Repeat("0", 64)); err == nil {
		t.Fatal("digest mismatch must fail")
	}
	if _, err := downloadDMG(srv.URL+"/bad", good); err == nil {
		t.Fatal("non-200 download must fail")
	}

	// Network error against a host that passes URL validation.
	closed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	allowTestHost(t, closed.URL)
	closedURL := closed.URL
	closed.Close()
	if _, err := downloadDMG(closedURL+"/file", good); err == nil {
		t.Fatal("connection error must fail")
	}
}

func TestValidateHTTPSURLEdges(t *testing.T) {
	if err := validateHTTPSURL("https://%zz"); err == nil {
		t.Fatal("malformed url must fail")
	}
	if err := validateHTTPSURL("https://"); err == nil {
		t.Fatal("url without host must fail")
	}
}

func TestLookupChecksumBranches(t *testing.T) {
	sum := strings.Repeat("e", 64)
	m := map[string]string{
		"exact.dmg":            sum,
		"sub/dir/other.dmg":    strings.Repeat("f", 64),
		"deep/path/target.dmg": strings.Repeat("1", 64),
	}
	if got, ok := lookupChecksum(m, "exact.dmg"); !ok || got != sum {
		t.Fatalf("direct lookup = (%q, %v)", got, ok)
	}
	if got, ok := lookupChecksum(m, "deep/path/target.dmg?v=2"); !ok || got != strings.Repeat("1", 64) {
		t.Fatalf("base-name lookup = (%q, %v)", got, ok)
	}
	if _, ok := lookupChecksum(m, "absent.dmg"); ok {
		t.Fatal("absent entry must not resolve")
	}
}

func TestVerifySignedReleaseAdditionalBranches(t *testing.T) {
	pub, priv := newTestSigningKey(t)

	t.Run("invalid public key", func(t *testing.T) {
		t.Setenv(updatePubKeyEnv, "not-a-key")
		if _, err := verifySignedRelease(&UpdateStatus{}, ""); err == nil {
			t.Fatal("invalid public key must fail")
		}
	})

	t.Run("missing manifest urls", func(t *testing.T) {
		t.Setenv(updatePubKeyEnv, hex.EncodeToString(pub))
		t.Setenv(updateManifestURLEnv, "")
		t.Setenv(updateManifestSigURLEnv, "")
		if _, err := verifySignedRelease(&UpdateStatus{}, ""); err == nil {
			t.Fatal("missing manifest URLs must fail")
		}
	})

	t.Run("fetch error", func(t *testing.T) {
		t.Setenv(updatePubKeyEnv, hex.EncodeToString(pub))
		t.Setenv(updateManifestURLEnv, "https://github.com/x/manifest.json")
		t.Setenv(updateManifestSigURLEnv, "https://github.com/x/manifest.json.sig")
		prev := fetchSignedRelease
		fetchSignedRelease = func(string, string) ([]byte, []byte, error) {
			return nil, nil, fmt.Errorf("boom")
		}
		t.Cleanup(func() { fetchSignedRelease = prev })
		if _, err := verifySignedRelease(&UpdateStatus{}, ""); err == nil {
			t.Fatal("fetch error must abort")
		}
	})

	t.Run("invalid signature encoding", func(t *testing.T) {
		m := testManifest()
		m.Version = "999.0.0"
		payload, _ := signTestManifest(t, priv, m)
		t.Setenv(updatePubKeyEnv, hex.EncodeToString(pub))
		t.Setenv(updateManifestURLEnv, "https://github.com/x/manifest.json")
		t.Setenv(updateManifestSigURLEnv, "https://github.com/x/manifest.json.sig")
		prev := fetchSignedRelease
		fetchSignedRelease = func(string, string) ([]byte, []byte, error) {
			return payload, []byte("!!!"), nil
		}
		t.Cleanup(func() { fetchSignedRelease = prev })
		if _, err := verifySignedRelease(&UpdateStatus{}, ""); err == nil {
			t.Fatal("undecodable signature must abort")
		}
	})

	t.Run("asset name derived from download url", func(t *testing.T) {
		m := testManifest()
		m.Version = "999.0.0"
		payload, sig := signTestManifest(t, priv, m)
		t.Setenv(updatePubKeyEnv, hex.EncodeToString(pub))
		t.Setenv(updateManifestURLEnv, "https://github.com/x/manifest.json")
		t.Setenv(updateManifestSigURLEnv, "https://github.com/x/manifest.json.sig")
		prev := fetchSignedRelease
		fetchSignedRelease = func(string, string) ([]byte, []byte, error) {
			return payload, []byte(hex.EncodeToString(sig)), nil
		}
		t.Cleanup(func() { fetchSignedRelease = prev })

		status := &UpdateStatus{DownloadURL: "https://objects.githubusercontent.com/" + m.Artifacts[0].Name}
		got, err := verifySignedRelease(status, "")
		if err != nil || got != m.Artifacts[0].SHA256 {
			t.Fatalf("derived artifact = (%q, %v)", got, err)
		}
	})
}

func TestParseEd25519PublicKeyEncodings(t *testing.T) {
	pub, _ := newTestSigningKey(t)
	encodings := []string{
		hex.EncodeToString(pub),
		base64.StdEncoding.EncodeToString(pub),
		base64.RawStdEncoding.EncodeToString(pub),
		base64.URLEncoding.EncodeToString(pub),
		base64.RawURLEncoding.EncodeToString(pub),
	}
	for _, raw := range encodings {
		if _, err := parseEd25519PublicKey(raw); err != nil {
			t.Errorf("parseEd25519PublicKey(%q) = %v", raw, err)
		}
	}
	if _, err := parseEd25519PublicKey("short"); err == nil {
		t.Fatal("invalid key must fail")
	}
}

func TestDecodeSignatureEncodings(t *testing.T) {
	sig := make([]byte, ed25519.SignatureSize)
	for i := range sig {
		sig[i] = byte(i)
	}
	if got, err := decodeSignature([]byte(hex.EncodeToString(sig))); err != nil || len(got) != ed25519.SignatureSize {
		t.Fatalf("hex decode = (%d, %v)", len(got), err)
	}
	if got, err := decodeSignature([]byte(base64.StdEncoding.EncodeToString(sig))); err != nil || len(got) != ed25519.SignatureSize {
		t.Fatalf("base64 decode = (%d, %v)", len(got), err)
	}
	if _, err := decodeSignature([]byte("bad")); err == nil {
		t.Fatal("invalid signature encoding must fail")
	}
}

func TestVerifyManifestPayloadAndValidationErrors(t *testing.T) {
	pub, priv := newTestSigningKey(t)

	// Validly signed payload that is not JSON.
	notJSON := []byte("{not json")
	if _, err := VerifyManifest(notJSON, ed25519.Sign(priv, notJSON), pub); err == nil {
		t.Fatal("non-JSON payload must fail to decode")
	}
	// Empty payload is rejected by the size guard.
	if _, err := VerifyManifest(nil, ed25519.Sign(priv, nil), pub); err == nil {
		t.Fatal("empty payload must be rejected")
	}

	emptyVersion := testManifest()
	emptyVersion.Version = "  "
	payload, sig := signTestManifest(t, priv, emptyVersion)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("manifest without version must be rejected")
	}

	noName := testManifest()
	noName.Artifacts[0].Name = ""
	payload, sig = signTestManifest(t, priv, noName)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("artifact without name must be rejected")
	}

	duplicate := testManifest()
	duplicate.Artifacts = append(duplicate.Artifacts, duplicate.Artifacts[0])
	payload, sig = signTestManifest(t, priv, duplicate)
	if _, err := VerifyManifest(payload, sig, pub); err == nil {
		t.Fatal("duplicate artifacts must be rejected")
	}
}

func TestVerifyManifestWithKeyRingBadHeader(t *testing.T) {
	if _, err := VerifyManifestWithKeyRing([]byte("{bad"), make([]byte, ed25519.SignatureSize), NewKeyRing()); err == nil {
		t.Fatal("malformed payload header must fail")
	}
	ring := NewKeyRing()
	if _, err := VerifyManifestWithKeyRing([]byte(`{"key_id":"  "}`), make([]byte, ed25519.SignatureSize), ring); err == nil {
		t.Fatal("blank key id must fail")
	}
}

func TestKeyRingAddKeyValidation(t *testing.T) {
	ring := NewKeyRing()
	pub, _ := newTestSigningKey(t)
	if err := ring.AddKey("   ", pub); err == nil {
		t.Fatal("empty key id must fail")
	}
	if err := ring.AddKey("k", pub[:8]); err == nil {
		t.Fatal("short public key must fail")
	}
}

func TestInstallDMGFailsWithoutMountableDMG(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if err := installDMG(filepath.Join(t.TempDir(), "x.dmg")); err == nil {
			t.Fatal("non-darwin must refuse automatic installation")
		}
		return
	}
	if err := installDMG(filepath.Join(t.TempDir(), "missing.dmg")); err == nil {
		t.Fatal("attaching a missing DMG must fail")
	}
}

func TestVerifyAppSignatureRejectsUnsignedBundle(t *testing.T) {
	if err := verifyAppSignature(filepath.Join(t.TempDir(), "NotAnApp.app")); err == nil {
		t.Fatal("an unsigned/nonexistent bundle must fail verification")
	}
}

func TestInstallAppWithRollback(t *testing.T) {
	root := t.TempDir()
	newSrc := filepath.Join(root, "src", "SeasAGI.app")
	if err := os.MkdirAll(newSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newSrc, "marker"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fresh install: destination does not exist yet.
	freshDest := filepath.Join(root, "apps", "SeasAGI.app")
	if err := installAppWithRollback(newSrc, freshDest); err != nil {
		t.Fatalf("fresh install: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(freshDest, "marker")); err != nil || string(data) != "new" {
		t.Fatalf("fresh install marker = (%q, %v)", data, err)
	}

	// Upgrade over an existing app: the old copy is backed up then removed.
	if err := os.WriteFile(filepath.Join(freshDest, "marker"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installAppWithRollback(newSrc, freshDest); err != nil {
		t.Fatalf("upgrade install: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(freshDest, "marker")); err != nil || string(data) != "new" {
		t.Fatalf("upgrade install marker = (%q, %v)", data, err)
	}
	matches, _ := filepath.Glob(freshDest + ".bak-*")
	if len(matches) != 0 {
		t.Fatalf("backup should be cleaned up, found %v", matches)
	}

	// Failed copy rolls the previous app back in place.
	if err := os.WriteFile(filepath.Join(freshDest, "marker"), []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installAppWithRollback(filepath.Join(root, "missing-src.app"), freshDest); err == nil {
		t.Fatal("copy from a missing source must fail")
	}
	if data, err := os.ReadFile(filepath.Join(freshDest, "marker")); err != nil || string(data) != "precious" {
		t.Fatalf("rollback marker = (%q, %v)", data, err)
	}
}

func TestRestoreApp(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest.app")
	backup := filepath.Join(root, "backup.app")
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "marker"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	restoreApp("", dest) // no-op when there is no backup
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("restoreApp with no backup must not create the destination")
	}

	restoreApp(backup, dest)
	if data, err := os.ReadFile(filepath.Join(dest, "marker")); err != nil || string(data) != "old" {
		t.Fatalf("restored marker = (%q, %v)", data, err)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("backup should be moved, not copied")
	}
}

func TestPerformUpdateSignedReleaseFailure(t *testing.T) {
	setBuildVersion(t, "1.0.0")
	setReleaseCheckURLFromServer := func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"tag_name":"v2.0.0","assets":[{"name":"SeasAGI.dmg","browser_download_url":"https://objects.githubusercontent.com/SeasAGI.dmg","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		}))
		t.Cleanup(srv.Close)
		setReleaseCheckURL(t, srv.URL)
	}
	setReleaseCheckURLFromServer(t)

	// An invalid signing key must abort before any download happens.
	t.Setenv(updatePubKeyEnv, "not-a-key")
	if err := PerformUpdate(); err == nil {
		t.Fatal("signed release verification failure must abort the update")
	}
}

func TestFetchSignedReleaseDefaultImplementation(t *testing.T) {
	payload := []byte(`{"version":"9.9.9"}`)
	sig := []byte("signature-bytes")

	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	})
	mux.HandleFunc("/manifest.json.sig", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(sig)
	})
	mux.HandleFunc("/broken.json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := newTLSUpdateServer(t, mux)

	gotPayload, gotSig, err := fetchSignedRelease(srv.URL+"/manifest.json", srv.URL+"/manifest.json.sig")
	if err != nil || string(gotPayload) != string(payload) || string(gotSig) != string(sig) {
		t.Fatalf("fetchSignedRelease = (%q, %q, %v)", gotPayload, gotSig, err)
	}

	if _, _, err := fetchSignedRelease(srv.URL+"/broken.json", srv.URL+"/manifest.json.sig"); err == nil {
		t.Fatal("manifest fetch error must propagate")
	}
	if _, _, err := fetchSignedRelease(srv.URL+"/manifest.json", srv.URL+"/broken.json"); err == nil {
		t.Fatal("signature fetch error must propagate")
	}
}

func TestFetchChecksumManifestReadError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/truncated", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("short"))
	})
	srv := newTLSUpdateServer(t, mux)

	if _, err := fetchChecksumManifest(srv.URL + "/truncated"); err == nil {
		t.Fatal("truncated body must surface a read error")
	}
}

func TestParseChecksumManifestSingleFieldLine(t *testing.T) {
	m := parseChecksumManifest([]byte("onlyonefield\n" + strings.Repeat("c", 64) + "  real.dmg\n"))
	if len(m) != 1 || m["real.dmg"] != strings.Repeat("c", 64) {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestLookupChecksumBaseName(t *testing.T) {
	sum := strings.Repeat("9", 64)
	m := map[string]string{"SeasAGI.dmg": sum}
	if got, ok := lookupChecksum(m, "nested/dir/SeasAGI.dmg"); !ok || got != sum {
		t.Fatalf("base lookup = (%q, %v)", got, ok)
	}
}

func TestDownloadDMGRejectsInvalidChecksumOnTrustedHost(t *testing.T) {
	if _, err := downloadDMG("https://github.com/SeasX/seasagi/releases/download/v1/pkg.dmg", ""); err == nil {
		t.Fatal("empty checksum must be rejected before download")
	}
}

func TestDownloadDMGTruncatedBody(t *testing.T) {
	srv := newTLSUpdateServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("short"))
	}))
	if _, err := downloadDMG(srv.URL+"/truncated", strings.Repeat("a", 64)); err == nil {
		t.Fatal("a truncated download must fail during the copy")
	}
}

func TestDownloadDMGCreateTempFailure(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := downloadDMG("https://github.com/SeasX/seasagi/releases/download/v1/pkg.dmg", strings.Repeat("a", 64)); err == nil {
		t.Fatal("temp dir failure must surface")
	}
}

func TestInstallDMGMountTempFailure(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only mount path")
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
	if err := installDMG(filepath.Join(t.TempDir(), "x.dmg")); err == nil {
		t.Fatal("mount temp dir failure must surface")
	}
}

func TestInstallAppWithRollbackMkdirFailure(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	appDest := filepath.Join(blocker, "SeasAGI.app")
	if err := installAppWithRollback(filepath.Join(root, "src.app"), appDest); err == nil {
		t.Fatal("uncreatable applications dir must fail")
	}
}

func TestInstallAppWithRollbackRenameFailure(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "readonly")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	appDest := filepath.Join(dir, "SeasAGI.app")
	if err := os.MkdirAll(appDest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := installAppWithRollback(filepath.Join(root, "src.app"), appDest); err == nil {
		t.Fatal("rename failure must be reported")
	}
}

func TestInstallAppWithRollbackMissingCopyResult(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A fake cp that reports success without creating the destination.
	script := "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "cp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	dest := filepath.Join(root, "SeasAGI.app")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "marker"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installAppWithRollback(filepath.Join(root, "src.app"), dest); err == nil {
		t.Fatal("missing copy result must be reported")
	}
	if data, err := os.ReadFile(filepath.Join(dest, "marker")); err != nil || string(data) != "old" {
		t.Fatalf("previous app should be restored, marker = (%q, %v)", data, err)
	}
}

func TestVerifyManifestWithKeyRingSignatureFailure(t *testing.T) {
	pub, _ := newTestSigningKey(t)
	_, wrongPriv := newTestSigningKey(t)
	payload, sig := signTestManifest(t, wrongPriv, testManifest())

	ring := NewKeyRing()
	if err := ring.AddKey("release-2026", pub); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyManifestWithKeyRing(payload, sig, ring); err == nil {
		t.Fatal("signature mismatch must propagate through the key ring")
	}
}

func TestKeyRingZeroValueLazilyInitialises(t *testing.T) {
	ring := &KeyRing{}
	pub, _ := newTestSigningKey(t)
	if err := ring.AddKey("k1", pub); err != nil {
		t.Fatalf("AddKey on zero value: %v", err)
	}
	if _, ok := ring.Get("k1"); !ok {
		t.Fatal("key should be retrievable")
	}
	if err := ring.Revoke("k1"); err != nil {
		t.Fatalf("Revoke on zero value: %v", err)
	}
	if _, ok := ring.Get("k1"); ok {
		t.Fatal("revoked key must not be returned")
	}
}
