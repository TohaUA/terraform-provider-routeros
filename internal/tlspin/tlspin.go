// Package tlspin checks a TLS server by the SHA-256 fingerprint of its leaf certificate.
package tlspin

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// ErrMismatch is wrapped by every error of VerifyPeerCertificate.
var ErrMismatch = errors.New("tls_fingerprint verification failed")

// Normalize accepts 64 hex characters with optional colons, spaces and a sha256: prefix, and returns them in lowercase.
func Normalize(raw string) (string, error) {
	clean := strings.TrimSpace(raw)
	if len(clean) >= len("sha256:") && strings.EqualFold(clean[:len("sha256:")], "sha256:") {
		clean = clean[len("sha256:"):]
	}
	clean = strings.ReplaceAll(clean, ":", "")
	clean = strings.ReplaceAll(clean, " ", "")
	clean = strings.ToLower(clean)
	if len(clean) != 64 {
		return "", fmt.Errorf("expected 64 hex characters (SHA-256), got length %d", len(clean))
	}
	if _, err := hex.DecodeString(clean); err != nil {
		return "", fmt.Errorf("must be hex-encoded SHA-256: %w", err)
	}
	return clean, nil
}

// VerifyPeerCertificate returns a tls.Config callback that accepts only the leaf certificate with this normalized fingerprint.
func VerifyPeerCertificate(expected string) func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) == 0 {
			return fmt.Errorf("%w: server presented no certificate", ErrMismatch)
		}
		sum := sha256.Sum256(rawCerts[0])
		got := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			return fmt.Errorf("%w: server certificate SHA-256 %s does not match expected %s", ErrMismatch, got, expected)
		}
		return nil
	}
}
