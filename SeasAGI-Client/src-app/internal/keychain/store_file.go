//go:build !darwin && !windows

package keychain

// Platforms such as Linux: prefer encrypted file storage (AES-256-GCM, master key 0600).
// Without a Secret Service dependency, this is the minimal implementation that persists credentials without exposing them to child processes;
// if org.freedesktop.secrets is integrated later, this file can be replaced with a secret-tool / D-Bus implementation.

func platformGet(keyID string) (string, error) {
	return fileStoreGet(keyID)
}

func platformSave(keyID, secret string) error {
	return fileStoreSave(keyID, secret)
}

func platformDelete(keyID string) error {
	return fileStoreDelete(keyID)
}
