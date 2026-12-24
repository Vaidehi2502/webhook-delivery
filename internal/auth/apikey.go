// Package auth handles API-key generation, hashing, and request
// authentication for tenants and the admin bootstrap.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
)

const (
	// keyScheme prefixes every issued key so tokens are self-identifying.
	keyScheme = "whsk_"
	// randomBytes is the entropy of the secret portion (256 bits).
	randomBytes = 32
	// prefixLen is how many leading characters of the full token form the
	// non-secret lookup prefix (includes the scheme).
	prefixLen = 13
)

// ErrMalformedKey is returned when a token is not a well-formed API key.
var ErrMalformedKey = errors.New("auth: malformed api key")

// GeneratedKey is the result of minting a new API key.
type GeneratedKey struct {
	// Plaintext is the full token. It is returned to the caller exactly once
	// and never stored.
	Plaintext string
	// Prefix is the non-secret lookup handle (indexed in the database).
	Prefix string
	// Hash is the SHA-256 of Plaintext, which is what gets persisted.
	Hash []byte
}

// GenerateKey mints a new high-entropy API key.
func GenerateKey() (GeneratedKey, error) {
	buf := make([]byte, randomBytes)
	if _, err := rand.Read(buf); err != nil {
		return GeneratedKey{}, err
	}
	token := keyScheme + base64.RawURLEncoding.EncodeToString(buf)
	return GeneratedKey{
		Plaintext: token,
		Prefix:    token[:prefixLen],
		Hash:      hashToken(token),
	}, nil
}

// HashKey returns the SHA-256 hash of a plaintext token.
func HashKey(token string) []byte { return hashToken(token) }

// PrefixOf extracts the lookup prefix from a plaintext token. It validates the
// scheme and minimum length.
func PrefixOf(token string) (string, error) {
	if !strings.HasPrefix(token, keyScheme) || len(token) < prefixLen+1 {
		return "", ErrMalformedKey
	}
	return token[:prefixLen], nil
}

// Matches reports, in constant time, whether token hashes to want.
func Matches(token string, want []byte) bool {
	got := hashToken(token)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// MatchesConst compares two already-computed values in constant time. Used for
// the static admin token.
func MatchesConst(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
