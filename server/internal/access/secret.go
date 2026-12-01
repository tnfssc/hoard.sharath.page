package access

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SecretFile is where an auto-generated secret lives inside DATA_DIR.
const SecretFile = "hoard.secret"

// LoadSecret returns HOARD_SECRET when set (at least 32 characters), else the
// secret stored in DATA_DIR/hoard.secret, creating it (0600) on first run.
// Changing it signs out every app session's state cookies in flight and
// rotates the Access JWT key; app sessions themselves are DB rows and survive.
func LoadSecret(env, dataDir string) ([]byte, error) {
	if env = strings.TrimSpace(env); env != "" {
		if len(env) < 32 {
			return nil, errors.New("HOARD_SECRET must be at least 32 characters (try: openssl rand -hex 32)")
		}
		return []byte(env), nil
	}
	p := filepath.Join(dataDir, SecretFile)
	if b, err := os.ReadFile(p); err == nil {
		s := strings.TrimSpace(string(b))
		if len(s) < 32 {
			return nil, fmt.Errorf("%s is shorter than 32 characters; delete it to regenerate", p)
		}
		return []byte(s), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	s := hex.EncodeToString(raw)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return LoadSecret("", dataDir) // lost a race with another process
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(s + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return []byte(s), nil
}

// keys are the purpose-bound keys derived from the server secret.
type keys struct {
	state  []byte // HMAC for state cookies
	jwt    ed25519.PrivateKey
	jwtKid string
}

func deriveKeys(secret []byte) (*keys, error) {
	derive := func(info string) ([]byte, error) {
		return hkdf.Key(sha256.New, secret, nil, "hoard access "+info, 32)
	}
	state, err := derive("state-cookie v1")
	if err != nil {
		return nil, err
	}
	seed, err := derive("jwt ed25519 v1")
	if err != nil {
		return nil, err
	}
	priv := ed25519.NewKeyFromSeed(seed)
	sum := sha256.Sum256(priv.Public().(ed25519.PublicKey))
	return &keys{state: state, jwt: priv, jwtKid: base64.RawURLEncoding.EncodeToString(sum[:8])}, nil
}

func (k *keys) mac(parts ...string) string {
	m := hmac.New(sha256.New, k.state)
	for _, p := range parts {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
