package connectors

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"hoard.sharath.page/server/internal/access"
	"strings"
)

// LoadSecret returns the server secret (HOARD_SECRET, else DATA_DIR/hoard.secret,
// created on first run). One loader for every feature: see access.LoadSecret.
func LoadSecret(dataDir string, getenv func(string) string) ([]byte, error) {
	return access.LoadSecret(getenv("HOARD_SECRET"), dataDir)
}

// Box seals connector secrets at rest with AES-256-GCM under a key derived
// from the server secret. Every ciphertext is bound (as GCM additional data)
// to the row and field it belongs to, so sealed values can't be swapped
// between connections.
type Box struct{ aead cipher.AEAD }

const sealVersion = "v1:"

// NewBox derives the connectors key from the server secret.
func NewBox(serverSecret []byte) (*Box, error) {
	if len(serverSecret) == 0 {
		return nil, errors.New("empty server secret")
	}
	key, err := hkdf.Key(sha256.New, serverSecret, nil, "hoard connectors v1", 32)
	if err != nil {
		return nil, err
	}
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

// ErrUnseal means a stored secret can't be decrypted: HOARD_SECRET (or
// DATA_DIR/hoard.secret) changed since it was written, or the row was edited.
var ErrUnseal = errors.New("stored secret can't be decrypted (was HOARD_SECRET changed?)")

// Seal encrypts plaintext for (rowID, field).
func (b *Box) Seal(plaintext []byte, rowID, field string) string {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	ct := b.aead.Seal(nonce, nonce, plaintext, aad(rowID, field))
	return sealVersion + base64.RawStdEncoding.EncodeToString(ct)
}

// Open decrypts a value made by Seal for the same (rowID, field).
func (b *Box) Open(sealed, rowID, field string) ([]byte, error) {
	enc, ok := strings.CutPrefix(sealed, sealVersion)
	if !ok {
		return nil, ErrUnseal
	}
	raw, err := base64.RawStdEncoding.DecodeString(enc)
	if err != nil || len(raw) < b.aead.NonceSize() {
		return nil, ErrUnseal
	}
	n := b.aead.NonceSize()
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], aad(rowID, field))
	if err != nil {
		return nil, ErrUnseal
	}
	return pt, nil
}

func aad(rowID, field string) []byte { return []byte("hoard/connectors\x00" + rowID + "\x00" + field) }
