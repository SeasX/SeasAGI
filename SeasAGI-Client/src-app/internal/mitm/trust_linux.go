//go:build linux

package mitm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const linuxCertPath = "/usr/local/share/ca-certificates/seasagi-mitm.crt"

type linuxTrustInstaller struct{}

func newPlatformTrustInstaller() TrustInstaller {
	return &linuxTrustInstaller{}
}

// NewTrustInstaller is the platform-common entry point, returning the TrustInstaller for the current platform.
func NewTrustInstaller() TrustInstaller {
	return newPlatformTrustInstaller()
}

// Install copies the CA certificate into the system CA directory and runs update-ca-certificates.
func (l *linuxTrustInstaller) Install(caPEM []byte) error {
	if installed, _ := l.IsInstalled(); installed {
		return nil
	}

	// Write to the system CA directory (requires root)
	if err := os.WriteFile(linuxCertPath, caPEM, 0o644); err != nil {
		return fmt.Errorf("write CA to system dir: %w", err)
	}

	// Run update-ca-certificates
	cmd := exec.Command("update-ca-certificates")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("update-ca-certificates: %w: %s", err, string(output))
	}
	return nil
}

// Uninstall removes the CA certificate and updates.
func (l *linuxTrustInstaller) Uninstall() error {
	if _, err := os.Stat(linuxCertPath); os.IsNotExist(err) {
		return nil
	}
	if err := os.Remove(linuxCertPath); err != nil {
		return fmt.Errorf("remove CA file: %w", err)
	}
	cmd := exec.Command("update-ca-certificates", "--fresh")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("update-ca-certificates --fresh: %w: %s", err, string(output))
	}
	return nil
}

// IsInstalled checks whether the CA certificate file exists.
func (l *linuxTrustInstaller) IsInstalled() (bool, error) {
	_, err := os.Stat(filepath.Clean(linuxCertPath))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, nil
}
