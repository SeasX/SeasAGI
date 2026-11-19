//go:build windows

package mitm

import (
	"fmt"
	"os/exec"
)

const windowsCertStore = "Root"

type windowsTrustInstaller struct{}

func newPlatformTrustInstaller() TrustInstaller {
	return &windowsTrustInstaller{}
}

// NewTrustInstaller is the platform-common entry point, returning the TrustInstaller for the current platform.
func NewTrustInstaller() TrustInstaller {
	return newPlatformTrustInstaller()
}

// Install uses certutil to install the CA certificate into the system root certificate store.
func (w *windowsTrustInstaller) Install(caPEM []byte) error {
	if installed, _ := w.IsInstalled(); installed {
		return nil
	}

	tmpFile, err := writeTempPEM(caPEM)
	if err != nil {
		return fmt.Errorf("write temp PEM: %w", err)
	}
	defer removeTempFile(tmpFile)

	// certutil -addstore -f Root <certfile>
	cmd := exec.Command("certutil", "-addstore", "-f", windowsCertStore, tmpFile)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("certutil -addstore: %w: %s", err, string(output))
	}
	return nil
}

// Uninstall uses certutil to remove the CA certificate from the system root certificate store.
func (w *windowsTrustInstaller) Uninstall() error {
	// certutil -delstore Root "SeasAGI MITM CA"
	cmd := exec.Command("certutil", "-delstore", windowsCertStore, "SeasAGI MITM CA")
	if output, err := cmd.CombinedOutput(); err != nil {
		// Ignore "not found" errors (idempotent)
		_ = output
	}
	return nil
}

// IsInstalled checks whether the CA certificate is already installed.
func (w *windowsTrustInstaller) IsInstalled() (bool, error) {
	// certutil -store Root "SeasAGI MITM CA"
	cmd := exec.Command("certutil", "-store", windowsCertStore, "SeasAGI MITM CA")
	if err := cmd.Run(); err != nil {
		return false, nil
	}
	return true, nil
}
