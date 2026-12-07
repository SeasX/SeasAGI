//go:build darwin

package mitm

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const darwinCertLabel = "SeasAGI MITM CA"

// Testability: the security CLI calls are extracted into package-level function variables, and the default implementation keeps the original behavior,
// so tests can substitute fakes and restore them in t.Cleanup (without changing external behavior).
var (
	securityRun = func(args ...string) error {
		return exec.Command("security", args...).Run()
	}
	securityCombinedOutput = func(args ...string) ([]byte, error) {
		return exec.Command("security", args...).CombinedOutput()
	}
)

type darwinTrustInstaller struct {
	certLabel string
}

func newPlatformTrustInstaller() TrustInstaller {
	return &darwinTrustInstaller{certLabel: darwinCertLabel}
}

// NewTrustInstaller is the platform-wide entry point and returns the TrustInstaller for the current platform.
func NewTrustInstaller() TrustInstaller {
	return newPlatformTrustInstaller()
}

// Install installs the CA certificate into the macOS system keychain.
// It prefers the current user keychain to avoid the case where "an old certificate already exists
// but the current CA is not trusted" because of system keychain permissions.
func (d *darwinTrustInstaller) Install(caPEM []byte) error {
	fingerprint, err := pemSHA256Fingerprint(caPEM)
	if err != nil {
		return fmt.Errorf("parse CA PEM: %w", err)
	}

	// Only treat the certificate as installed when a certificate with the same name has a matching
	// fingerprint, to avoid false positives caused by a "leftover old certificate".
	if installed, _ := d.isInstalledFingerprint(fingerprint); installed {
		return nil
	}

	tmpFile, err := writeTempPEM(caPEM)
	if err != nil {
		return fmt.Errorf("write temp PEM: %w", err)
	}
	defer removeTempFile(tmpFile)

	userKeychain := darwinUserKeychainPath()

	// An old certificate with the same name would make StartMITM wrongly assume it is trusted,
	// so try to clean it up first.
	_ = d.uninstallFromKeychain(userKeychain)
	_ = d.uninstallFromKeychain("/Library/Keychains/System.keychain")

	// Prefer installing into the user keychain. macOS native trust / reqwest usually read from
	// here, and it does not require administrator privileges.
	if err := d.installToKeychain(userKeychain, tmpFile); err != nil {
		return err
	}

	// Try to also sync to System.keychain; without administrator privileges this does not affect
	// the user-level client trust chain.
	_ = d.installToKeychain("/Library/Keychains/System.keychain", tmpFile)

	if installed, _ := d.isInstalledFingerprint(fingerprint); !installed {
		return fmt.Errorf("CA certificate install verification failed")
	}
	return nil
}

// Uninstall removes the CA certificate from the user/system keychains.
func (d *darwinTrustInstaller) Uninstall() error {
	userKeychain := darwinUserKeychainPath()
	if err := d.uninstallFromKeychain(userKeychain); err != nil {
		return err
	}
	if err := d.uninstallFromKeychain("/Library/Keychains/System.keychain"); err != nil {
		// Lack of permission on System.keychain should not block user-level cleanup.
		if !isDarwinPermissionErr(err) {
			return err
		}
	}
	return nil
}

// IsInstalled reports whether the CA certificate is already installed in the user or system keychain.
func (d *darwinTrustInstaller) IsInstalled() (bool, error) {
	userKeychain := darwinUserKeychainPath()
	for _, keychain := range []string{userKeychain, "/Library/Keychains/System.keychain"} {
		if err := securityRun("find-certificate", "-a", "-c", d.certLabel, keychain); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func (d *darwinTrustInstaller) isInstalledFingerprint(fingerprint string) (bool, error) {
	userKeychain := darwinUserKeychainPath()
	for _, keychain := range []string{userKeychain, "/Library/Keychains/System.keychain"} {
		ok, err := darwinKeychainHasFingerprint(keychain, d.certLabel, fingerprint)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (d *darwinTrustInstaller) installToKeychain(keychain, certFile string) error {
	if output, err := securityCombinedOutput("add-trusted-cert", "-d", "-r", "trustRoot", "-p", "ssl", "-k", keychain, certFile); err != nil {
		return fmt.Errorf("security add-trusted-cert (%s): %w: %s", keychain, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (d *darwinTrustInstaller) uninstallFromKeychain(keychain string) error {
	if output, err := securityCombinedOutput("delete-certificate", "-c", d.certLabel, keychain); err != nil {
		out := string(output)
		if strings.Contains(out, "could not be found") || strings.Contains(out, "The specified item could not be found") {
			return nil
		}
		if isDarwinPermissionErr(fmt.Errorf("%w: %s", err, out)) {
			return fmt.Errorf("security delete-certificate (%s): %w: %s", keychain, err, strings.TrimSpace(out))
		}
		return fmt.Errorf("security delete-certificate (%s): %w: %s", keychain, err, strings.TrimSpace(out))
	}
	return nil
}

func darwinKeychainHasFingerprint(keychain, certLabel, fingerprint string) (bool, error) {
	output, err := securityCombinedOutput("find-certificate", "-a", "-c", certLabel, "-Z", keychain)
	if err != nil {
		out := string(output)
		if strings.Contains(out, "could not be found") || strings.TrimSpace(out) == "" {
			return false, nil
		}
		return false, fmt.Errorf("security find-certificate (%s): %w: %s", keychain, err, strings.TrimSpace(out))
	}
	return strings.Contains(strings.ToUpper(string(output)), strings.ToUpper(fingerprint)), nil
}

func pemSHA256Fingerprint(caPEM []byte) (string, error) {
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return "", fmt.Errorf("decode certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("parse certificate: %w", err)
	}
	sum := sha256.Sum256(cert.Raw)
	return fmt.Sprintf("%X", sum[:]), nil
}

func darwinUserKeychainPath() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	}
	return "login.keychain-db"
}

func isDarwinPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "user interaction is not allowed") ||
		strings.Contains(text, "authorization") ||
		strings.Contains(text, "auth failed") ||
		strings.Contains(text, "permission denied")
}
