// Package secrets encrypts values kept in the database, such as provider
// credentials, with AES-256-GCM.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// KeySize is the length of a key in bytes (AES-256).
const KeySize = 32

const sealedPrefix = "v1."

// ErrUnreadable means no configured key opens a sealed value.
var ErrUnreadable = errors.New("sealed value cannot be opened with the configured keys")

// Box seals with the current key and opens with the current or a previous one,
// so a key can be rotated: add the new key, reseal everything, drop the old one.
type Box struct {
	current  cipher.AEAD
	previous []cipher.AEAD
}

// ParseKey decodes a base64 key (standard or URL alphabet) of KeySize bytes.
func ParseKey(encoded string) ([]byte, error) {
	clean := strings.TrimSpace(encoded)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if key, err := enc.DecodeString(clean); err == nil {
			if len(key) != KeySize {
				return nil, fmt.Errorf("key is %d bytes, want %d", len(key), KeySize)
			}
			return key, nil
		}
	}
	return nil, errors.New("key is not base64")
}

// New builds a box from the current key and any previous keys.
func New(current []byte, previous ...[]byte) (*Box, error) {
	aead, err := newAEAD(current)
	if err != nil {
		return nil, fmt.Errorf("current key: %w", err)
	}
	b := &Box{current: aead}
	for i, key := range previous {
		old, err := newAEAD(key)
		if err != nil {
			return nil, fmt.Errorf("previous key %d: %w", i+1, err)
		}
		b.previous = append(b.previous, old)
	}
	return b, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("key is %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

// Seal encrypts plain with the current key: "v1." + base64(nonce || ciphertext).
func (b *Box) Seal(plain []byte) (string, error) {
	nonce := make([]byte, b.current.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := b.current.Seal(nonce, nonce, plain, nil)
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Open decrypts a sealed value. current is false when a previous key opened
// it, meaning the value should be sealed again with the current key.
func (b *Box) Open(sealed string) (plain []byte, current bool, err error) {
	raw, ok := strings.CutPrefix(sealed, sealedPrefix)
	if !ok {
		return nil, false, errors.New("not a sealed value")
	}
	data, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return nil, false, fmt.Errorf("decode sealed value: %w", err)
	}
	if plain, ok := open(b.current, data); ok {
		return plain, true, nil
	}
	for _, old := range b.previous {
		if plain, ok := open(old, data); ok {
			return plain, false, nil
		}
	}
	return nil, false, ErrUnreadable
}

func open(aead cipher.AEAD, data []byte) ([]byte, bool) {
	size := aead.NonceSize()
	if len(data) < size {
		return nil, false
	}
	plain, err := aead.Open(nil, data[:size], data[size:], nil)
	return plain, err == nil
}
