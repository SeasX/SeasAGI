package mitm

import "os"

// writeTempPEM writes PEM bytes to a unique temp file with 0600 permissions and returns the file path.
// It uses CreateTemp so a fixed path cannot be preempted by other local processes (CL-S11).
func writeTempPEM(pemData []byte) (string, error) {
	f, err := os.CreateTemp("", "seasagi-mitm-ca-*.pem")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err := f.Write(pemData); err != nil {
		f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// removeTempFile deletes a temp file, ignoring errors.
func removeTempFile(path string) {
	_ = os.Remove(path)
}
