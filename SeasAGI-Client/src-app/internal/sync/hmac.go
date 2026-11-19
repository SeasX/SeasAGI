package sync

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
)

// HMACSigner is an HMAC-SHA256 signer.
type HMACSigner struct {
	secret []byte
}

// NewHMACSigner creates a signer.
func NewHMACSigner(secret string) *HMACSigner {
	return &HMACSigner{secret: []byte(secret)}
}

// Sign signs the data and returns the hex-encoded HMAC.
func (s *HMACSigner) Sign(data []byte) string {
	h := hmac.New(sha256.New, s.secret)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// Verify verifies a signature (constant-time comparison, preventing timing attacks).
func (s *HMACSigner) Verify(data []byte, signature string) bool {
	h := hmac.New(sha256.New, s.secret)
	h.Write(data)
	expected := h.Sum(nil)

	signatureBytes, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}

	if len(expected) != len(signatureBytes) {
		return false
	}

	return subtle.ConstantTimeCompare(expected, signatureBytes) == 1
}

// SignString signs a string.
func (s *HMACSigner) SignString(data string) string {
	return s.Sign([]byte(data))
}

// VerifyString verifies a string signature.
func (s *HMACSigner) VerifyString(data, signature string) bool {
	return s.Verify([]byte(data), signature)
}

// ComputeVersionHash computes the deterministic version hash of config data.
func ComputeVersionHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// VerifySignatureWithKey verifies a signature with the given key (convenience function).
func VerifySignatureWithKey(data []byte, signature, secret string) bool {
	signer := NewHMACSigner(secret)
	return signer.Verify(data, signature)
}

// SignWithKey signs with the given key (convenience function).
func SignWithKey(data []byte, secret string) string {
	signer := NewHMACSigner(secret)
	return signer.Sign(data)
}

// ValidateTimestamp checks whether a timestamp is within its validity period (anti-replay attack).
func ValidateTimestamp(timestamp int64, maxAgeSeconds int64, currentTime int64) bool {
	diff := currentTime - timestamp
	if diff < 0 {
		diff = -diff
	}
	return diff <= maxAgeSeconds
}

// FormatSignatureError formats a signature verification error.
func FormatSignatureError(reason string) string {
	return fmt.Sprintf("signature verification failed: %s", reason)
}
