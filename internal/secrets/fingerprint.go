package secrets

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

const fingerprintInfo = "bloom/fingerprint/v1/"

// NewFingerprint returns a keyed hash for one purpose. The same text always gives the same
// fingerprint in one installation, and nobody can guess a text from it without the key.
func NewFingerprint(master []byte, purpose string) (func(parts ...string) string, error) {
	if len(master) == 0 || purpose == "" {
		return nil, errors.New("derive fingerprint key: master secret and purpose are required")
	}
	key, err := hkdf.Key(sha256.New, master, nil, fingerprintInfo+purpose, sha256.Size)
	if err != nil {
		return nil, fmt.Errorf("derive fingerprint key: %w", err)
	}
	return func(parts ...string) string {
		mac := hmac.New(sha256.New, key)
		var input []byte
		for _, part := range parts {
			input = appendField(input, part)
		}
		mac.Write(input)
		return hex.EncodeToString(mac.Sum(nil))
	}, nil
}
