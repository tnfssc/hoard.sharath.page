package relay

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hashicorp/yamux"

	"hoard.sharath.page/server/internal/config"
)

// grant is one RELAY_TOKENS entry. Only the hash of the token is kept.
type grant struct {
	id       string // first 8 bytes of the token hash, for logs
	hash     [32]byte
	suffixes []string
}

// grants authorizes presented tokens and checks hostnames against suffixes.
type grants []grant

func newGrants(toks []config.RelayToken) grants {
	out := make(grants, 0, len(toks))
	for _, t := range toks {
		h := sha256.Sum256([]byte(t.Token))
		out = append(out, grant{id: hex.EncodeToString(h[:8]), hash: h, suffixes: t.Suffixes})
	}
	return out
}

// authorize returns the grant for presented. Every entry is compared so the
// time taken does not reveal which token prefix matched.
func (g grants) authorize(presented string) (grant, bool) {
	h := sha256.Sum256([]byte(presented))
	var found grant
	ok := false
	for _, e := range g {
		if subtle.ConstantTimeCompare(h[:], e.hash[:]) == 1 {
			found, ok = e, true
		}
	}
	return found, ok
}

// matchLen returns the length of the longest suffix in suffixes that host
// falls under (equal to it, or a subdomain), or -1.
func matchLen(suffixes []string, host string) int {
	best := -1
	for _, s := range suffixes {
		if (host == s || strings.HasSuffix(host, "."+s)) && len(s) > best {
			best = len(s)
		}
	}
	return best
}

// session is one connected home agent.
type session struct {
	grant  grant
	mux    *yamux.Session
	max    int64
	active atomic.Int64 // proxied connections in flight
}

// acquire reserves a connection slot, false when the agent is at its cap.
func (s *session) acquire() bool {
	for {
		n := s.active.Load()
		if n >= s.max {
			return false
		}
		if s.active.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (s *session) release() { s.active.Add(-1) }

// registry holds the connected agent per token. One token, one agent: a
// newer connection with the same token replaces the older one.
type registry struct {
	mu   sync.Mutex
	byID map[string]*session
}

func newRegistry() *registry { return &registry{byID: map[string]*session{}} }

// put registers s and returns the session it replaced, if any.
func (r *registry) put(s *session) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.byID[s.grant.id]
	r.byID[s.grant.id] = s
	return old
}

// remove unregisters s, unless a newer session has already replaced it.
func (r *registry) remove(s *session) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID[s.grant.id] == s {
		delete(r.byID, s.grant.id)
	}
}

// route returns the connected agent whose suffix matches host most
// specifically, or nil.
func (r *registry) route(host string) *session {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *session
	bestLen := -1
	for _, s := range r.byID {
		if n := matchLen(s.grant.suffixes, host); n > bestLen {
			best, bestLen = s, n
		}
	}
	return best
}

func (r *registry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.byID)
}
