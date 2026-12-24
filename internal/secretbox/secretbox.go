// Package secretbox provides authenticated encryption for secrets stored at
// rest (endpoint signing secrets). It uses AES-256-GCM: every ciphertext is
// prefixed with a fresh random nonce and carries a GCM authentication tag, so
// a tampered or truncated value fails to decrypt rather than returning garbage.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// KeyBytes is the required length of the AES-256 key.
const KeyBytes = 32

// ErrInvalidCiphertext is returned when a stored value cannot be authenticated
// and decrypted (wrong key, corruption, or tampering).
var ErrInvalidCiphertext = errors.New("secretbox: invalid ciphertext")

// Cipher seals and opens secret values. Implementations must be safe for
// concurrent use.
type Cipher interface {
	// Seal encrypts plaintext, returning a self-describing ciphertext.
	Seal(plaintext []byte) ([]byte, error)
	// Open decrypts a value produced by Seal.
	Open(ciphertext []byte) ([]byte, error)
}

// aesgcm is an AES-256-GCM Cipher.
type aesgcm struct {
	aead      cipher.AEAD
	nonceSize int
}

// New builds an AES-256-GCM Cipher from a base64-encoded 32-byte key (standard
// or raw, padded or not). Generate one with:
//
//	openssl rand -base64 32
func New(keyB64 string) (Cipher, error) {
	key, err := decodeKey(keyB64)
	if err != nil {
		return nil, err
	}
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("secretbox: key must be %d bytes, got %d", KeyBytes, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: new gcm: %w", err)
	}
	return &aesgcm{aead: aead, nonceSize: aead.NonceSize()}, nil
}

func (a *aesgcm) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, a.nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("secretbox: read nonce: %w", err)
	}
	// Output layout: nonce || ciphertext+tag. Seal appends to its first arg,
	// so the nonce ends up as the prefix of the returned slice.
	return a.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (a *aesgcm) Open(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < a.nonceSize {
		return nil, ErrInvalidCiphertext
	}
	nonce, body := ciphertext[:a.nonceSize], ciphertext[a.nonceSize:]
	plaintext, err := a.aead.Open(nil, nonce, body, nil)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	return plaintext, nil
}

// Passthrough stores secrets unencrypted. It exists only so the service can run
// with no key configured in development; it is refused in production.
type Passthrough struct{}

func (Passthrough) Seal(plaintext []byte) ([]byte, error)  { return clone(plaintext), nil }
func (Passthrough) Open(ciphertext []byte) ([]byte, error) { return clone(ciphertext), nil }

func clone(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// decodeKey accepts standard or URL base64, with or without padding.
func decodeKey(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("secretbox: key is not valid base64")
}
