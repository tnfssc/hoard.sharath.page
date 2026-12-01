package access

import (
	"crypto/subtle"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/auth"
)

// CodeTTL is how long an authorization code stays redeemable.
const CodeTTL = 60 * time.Second

// maxCodes bounds outstanding codes so a flood of authorize hits can't grow
// memory without limit (each needs a signed-in user anyway).
const maxCodes = 100_000

// code is what the control plane hands the app host through the browser:
// single use, short-lived, bound to one app and one state.
type code struct {
	userID    string
	appID     string
	stateHash string
	exp       time.Time
}

// codeStore keeps codes in memory, keyed by SHA-256 of the code. Codes are
// minted and redeemed by the same process, so nothing needs to persist: a
// restart only fails flows that were mid-redirect.
type codeStore struct {
	mu    sync.Mutex
	codes map[string]code
}

func newCodeStore() *codeStore { return &codeStore{codes: map[string]code{}} }

func (cs *codeStore) issue(c code) string {
	raw := auth.NewToken()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.codes) >= maxCodes {
		cs.sweepLocked(time.Now())
		if len(cs.codes) >= maxCodes {
			cs.codes = map[string]code{}
		}
	}
	cs.codes[auth.HashToken(raw)] = c
	return raw
}

// redeem consumes a code. It is deleted on any attempt, so a code that was
// presented with the wrong app or state can't be retried.
func (cs *codeStore) redeem(raw, appID, state string, now time.Time) (code, bool) {
	h := auth.HashToken(raw)
	cs.mu.Lock()
	c, ok := cs.codes[h]
	delete(cs.codes, h)
	cs.mu.Unlock()
	if !ok || now.After(c.exp) || c.appID != appID {
		return code{}, false
	}
	if subtle.ConstantTimeCompare([]byte(c.stateHash), []byte(auth.HashToken(state))) != 1 {
		return code{}, false
	}
	return c, true
}

func (cs *codeStore) sweep(now time.Time) {
	cs.mu.Lock()
	cs.sweepLocked(now)
	cs.mu.Unlock()
}

func (cs *codeStore) sweepLocked(now time.Time) {
	for k, c := range cs.codes {
		if now.After(c.exp) {
			delete(cs.codes, k)
		}
	}
}
