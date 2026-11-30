package localtoken

import "github.com/SeasAGI/SeasAGI-Client/internal/keychain"

// Store is the unified entry point for the local gateway token.
// Tokens are stored only in the OS keychain (an encrypted file on non-macOS) and are no longer written to SQLite in plaintext (CL-S12).
type Store struct{}

// keychain hooks are package-level variables (default unchanged) so tests can inject an
// in-memory implementation instead of touching the real OS keychain.
var (
	getOrCreateAccessToken = keychain.GetOrCreateAccessToken
	getAccessToken         = keychain.GetAccessToken
	resetAccessToken       = keychain.ResetAccessToken
)

// NewStore keeps the legacy constructor signature so main and App can migrate incrementally.
func NewStore() (*Store, error) {
	return &Store{}, nil
}

func (s *Store) Close() error {
	return nil
}

// GetOrCreate returns the local gateway token, generating and storing one in the keychain if absent.
func (s *Store) GetOrCreate() (string, error) {
	return getOrCreateAccessToken()
}

// Get returns the existing token, or an error if it is absent or cannot be read.
func (s *Store) Get() (string, error) {
	return getAccessToken()
}

// Reset generates and saves a new token, invalidating the old one immediately.
func (s *Store) Reset() (string, error) {
	return resetAccessToken()
}
