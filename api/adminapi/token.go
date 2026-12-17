package adminapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"github.com/pkg/errors"
)

// tokenValueBytes is the entropy of a generated admin token value (256 bits).
const tokenValueBytes = 32

// generateTokenValue returns a fresh random token value and its SHA-256 hash.
// The value (base64url) is what a client transmits; the hash is the SHA-256 of
// that transmitted string, which is what the server stores and looks up.
func generateTokenValue() (value string, hash []byte, err error) {
	buf := make([]byte, tokenValueBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, errors.Wrap(err, "generate token value")
	}
	value = base64.RawURLEncoding.EncodeToString(buf)
	return value, hashTokenValue(value), nil
}

// hashTokenValue returns the SHA-256 of a token value for storage/lookup.
func hashTokenValue(value string) []byte {
	sum := sha256.Sum256([]byte(value))
	return sum[:]
}
