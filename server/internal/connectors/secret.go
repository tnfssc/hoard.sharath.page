package connectors

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// SecretFile is the auto-generated server secret under DATA_DIR, used when
// HOARD_SECRET is unset. Other features (Access) read the same file; whoever
// starts first creates it.
const SecretFile = "hoard.secret"

// LoadSecret returns HOARD_SECRET, else the contents of DATA_DIR/hoard.secret,
// creating that file (0600, 32 random bytes as hex) when missing. The value is
// treated as opaque bytes and only ever fed to HKDF, so any format another
// writer chose works.
func LoadSecret(dataDir string, getenv func(string) string) ([]byte, error) {
	if v := strings.TrimSpace(getenv("HOARD_SECRET")); v != "" {
		if len(v) < 16 {
			return nil, errors.New("HOARD_SECRET must be at least 16 characters")
		}
		return []byte(v), nil
	}
	p := filepath.Join(dataDir, SecretFile)
	if b, err := os.ReadFile(p); err == nil {
		if v := strings.TrimSpace(string(b)); len(v) >= 16 {
			return []byte(v), nil
		}
		return nil, fmt.Errorf("%s is shorter than 16 characters; delete it to regenerate (stored connector secrets become unreadable)", p)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	v := hex.EncodeToString(raw)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// Another component created it between our read and create.
		return LoadSecret(dataDir, func(string) string { return "" })
	}
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", p, err)
	}
	if _, err := f.WriteString(v + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return []byte(v), nil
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
