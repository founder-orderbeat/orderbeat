// Package secrets encrypts small values (API keys, tokens) before they are stored.
// Values are sealed with AES-256-GCM and stored as "enc:v1:<base64(nonce|ciphertext)>".
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const prefix = "enc:v1:"

// Box seals and opens secret strings with one key.
type Box struct {
	aead cipher.AEAD
}

// New builds a Box from a base64-encoded 32-byte key.
func New(keyB64 string) (*Box, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(keyB64))
	if err != nil {
		return nil, fmt.Errorf("decode SECRETS_ENCRYPTION_KEY: %w", err)
	}
	if len(key) != 32 {
		return nil, errors.New("SECRETS_ENCRYPTION_KEY must decode to 32 bytes")
	}
	return newBox(key)
}

// NewDevBox derives a key from another secret. Only for local development,
// where SECRETS_ENCRYPTION_KEY is not set.
func NewDevBox(seed string) *Box {
	sum := sha256.Sum256([]byte("orderbeat-dev-secrets:" + seed))
	b, _ := newBox(sum[:])
	return b
}

func newBox(key []byte) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts a value. Empty values and already-sealed values are returned unchanged.
func (b *Box) Seal(plain string) (string, error) {
	if plain == "" || strings.HasPrefix(plain, prefix) {
		return plain, nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nil, nonce, []byte(plain), nil)
	return prefix + base64.StdEncoding.EncodeToString(append(nonce, ct...)), nil
}

// Open decrypts a sealed value. Legacy plain-text values are returned as-is so
// existing data keeps working until it is next saved (and then gets sealed).
func (b *Box) Open(stored string) (string, error) {
	if !strings.HasPrefix(stored, prefix) {
		return stored, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, prefix))
	if err != nil {
		return "", fmt.Errorf("decode sealed secret: %w", err)
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("sealed secret too short")
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt secret: wrong SECRETS_ENCRYPTION_KEY?")
	}
	return string(plain), nil
}

// IsSealed reports whether a stored value is encrypted.
func IsSealed(stored string) bool { return strings.HasPrefix(stored, prefix) }
