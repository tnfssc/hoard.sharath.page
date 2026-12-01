package access

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
)

// AssertionTTL is how long a Hoard-Access-Jwt-Assertion stays valid. A fresh
// one is minted for every request, so it only needs to outlive forwarding.
const AssertionTTL = 5 * time.Minute

// Claims is the payload of Hoard-Access-Jwt-Assertion.
type Claims struct {
	Iss   string `json:"iss"`            // control-plane URL (BASE_URL)
	Aud   string `json:"aud"`            // app id
	Sub   string `json:"sub"`            // user id
	Email string `json:"email"`          // lowercased
	Org   string `json:"org"`            // the app's org id
	App   string `json:"app"`            // app id
	Host  string `json:"host"`           // app hostname
	Role  string `json:"role,omitempty"` // role in the app's org; absent for non-members
	Iat   int64  `json:"iat"`
	Exp   int64  `json:"exp"`
}

func (k *keys) sign(c Claims) string {
	payload, _ := json.Marshal(c)
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT","kid":"` + k.jwtKid + `"}`))
	signing := head + "." + base64.RawURLEncoding.EncodeToString(payload)
	sig := ed25519.Sign(k.jwt, []byte(signing))
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// jwks is the JSON Web Key Set that verifies assertions.
func (k *keys) jwks() []byte {
	pub := k.jwt.Public().(ed25519.PublicKey)
	b, _ := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "use": "sig",
		"kid": k.jwtKid, "x": base64.RawURLEncoding.EncodeToString(pub),
	}}})
	return b
}

func (k *keys) serveJWKS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Write(k.jwks())
}
