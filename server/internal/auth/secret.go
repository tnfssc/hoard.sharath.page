// Package auth holds hoard's credential primitives (password hashing, opaque
// tokens, API keys) and the guard chain that turns a request's principal into
// an authorized tenant. Tenant always comes from the session's active org or
// the API key's org, never from the URL.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters: OWASP's 19 MiB / t=2 / p=1 baseline, small enough for
// a 512 MB VPS under sign-in bursts.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

const (
	MinPasswordLen = 8
	MaxPasswordLen = 256
)

var ErrPasswordLength = fmt.Errorf("password must be %d to %d characters", MinPasswordLen, MaxPasswordLen)

// HashPassword returns a PHC-formatted argon2id hash.
func HashPassword(password string) (string, error) {
	if len(password) < MinPasswordLen || len(password) > MaxPasswordLen {
		return "", ErrPasswordLength
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks password against a hash from HashPassword, honouring
// the parameters stored in the hash so they can be raised later.
func VerifyPassword(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is verified against when an email is unknown so sign-in timing
// does not reveal which accounts exist.
var dummyHash, _ = HashPassword("not-a-real-password")

// BurnPasswordCheck spends the same time as a real verification.
func BurnPasswordCheck(password string) { VerifyPassword(dummyHash, password) }

// NewToken returns 32 random bytes, base64url without padding.
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewID returns a prefixed 128-bit random identifier, e.g. "usr_3f…".
func NewID(prefix string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + "_" + hex.EncodeToString(b)
}

// HashToken is how sessions and API keys are stored: the raw value has 256
// bits of entropy, so a fast hash is enough and no server secret is needed.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// APIKeyPrefix marks hoard API keys so scanners and humans recognise them.
const APIKeyPrefix = "hrd_"

// NewAPIKey returns the full key (shown once) and its display prefix.
func NewAPIKey() (key, display string) {
	key = APIKeyPrefix + NewToken()
	return key, key[:len(APIKeyPrefix)+6]
}

var ErrNotAPIKey = errors.New("not a hoard API key")

// ParseBearer extracts an API key from an Authorization header value.
func ParseBearer(header string) (string, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || !strings.HasPrefix(token, APIKeyPrefix) || len(token) < len(APIKeyPrefix)+20 {
		return "", ErrNotAPIKey
	}
	return token, nil
}
