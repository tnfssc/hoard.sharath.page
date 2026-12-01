package access

import (
	"context"
	"errors"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// sessionCacheTTL caps how long a resolved app session is reused. Entries also
// die at the next committed DB write (see sessionEntry.gen), so sign-out,
// bans, member removal and policy edits take effect on the next request.
const sessionCacheTTL = 30 * time.Second

const maxCachedSessions = 20_000

type sessionEntry struct {
	appID string
	id    Identity
	ok    bool
	exp   time.Time
	// gen is store.Changed() as it was before the DB reads: it closes on the
	// next committed write, which makes the entry stale.
	gen <-chan struct{}
}

type sessionCache struct {
	mu sync.Mutex
	m  map[string]sessionEntry
}

func newSessionCache() *sessionCache { return &sessionCache{m: map[string]sessionEntry{}} }

func (c *sessionCache) get(key string, now time.Time) (sessionEntry, bool) {
	c.mu.Lock()
	e, ok := c.m[key]
	c.mu.Unlock()
	if !ok || now.After(e.exp) {
		return sessionEntry{}, false
	}
	select {
	case <-e.gen:
		return sessionEntry{}, false
	default:
		return e, true
	}
}

func (c *sessionCache) put(key string, e sessionEntry) {
	c.mu.Lock()
	if len(c.m) >= maxCachedSessions {
		c.m = map[string]sessionEntry{}
	}
	c.m[key] = e
	c.mu.Unlock()
}

// identity resolves an app-session cookie for app. ok is false when the
// session is unknown, expired, for another app, or its user is gone or banned.
func (s *Service) identity(ctx context.Context, token string, app App) (Identity, bool, error) {
	key := auth.HashToken(token)
	now := s.now()
	if e, hit := s.cache.get(key, now); hit {
		return e.id, e.ok && e.appID == app.ID, nil
	}
	gen := s.st.Changed()
	e := sessionEntry{gen: gen, exp: now.Add(sessionCacheTTL)}
	sess, err := appSessionByToken(ctx, s.st.DB(), key, now.UnixMilli())
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.cache.put(key, e)
		return Identity{}, false, nil
	case err != nil:
		return Identity{}, false, err
	}
	e.appID = sess.AppID
	if exp := time.UnixMilli(sess.ExpiresAt); exp.Before(e.exp) {
		e.exp = exp
	}
	u, err := store.UserByID(ctx, s.st.DB(), sess.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Identity{}, false, err
	}
	if u != nil && u.BannedAt == nil {
		role, err := store.MemberRole(ctx, s.st.DB(), app.OrgID, u.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Identity{}, false, err
		}
		e.id = Identity{UserID: u.ID, Email: u.Email, OrgRole: role}
		e.ok = true
	}
	// Sessions are bound to one app, so the org role above is the right one
	// whenever appID matches; mismatches are never ok.
	s.cache.put(key, e)
	return e.id, e.ok && e.appID == app.ID, nil
}
