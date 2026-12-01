package apps

import (
	"context"
	"errors"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/store"
)

// Site is what the data plane needs to serve one app host.
type Site struct {
	App *App
	// DeployDir is the active deployment's file tree; empty when the app has
	// never been deployed.
	DeployDir string
}

// cacheTTL bounds staleness for writes made by another process (none today:
// every mutation goes through Service, which invalidates). Unknown labels are
// cached too, so random-host floods don't each cost a query.
const cacheTTL = 5 * time.Second

type cacheEntry struct {
	site *Site // nil = no such app
	exp  time.Time
}

type cache struct {
	mu      sync.Mutex
	byLabel map[string]cacheEntry
	byID    map[string]cacheEntry
}

func newCache() *cache {
	return &cache{byLabel: map[string]cacheEntry{}, byID: map[string]cacheEntry{}}
}

func (c *cache) invalidate() {
	c.mu.Lock()
	c.byLabel = map[string]cacheEntry{}
	c.byID = map[string]cacheEntry{}
	c.mu.Unlock()
}

func (c *cache) get(m map[string]cacheEntry, k string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := m[k]
	if !ok || time.Now().After(e.exp) {
		return cacheEntry{}, false
	}
	return e, true
}

func (c *cache) put(label, id string, site *Site) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.byLabel) > 10000 {
		c.byLabel = map[string]cacheEntry{}
		c.byID = map[string]cacheEntry{}
	}
	e := cacheEntry{site: site, exp: time.Now().Add(cacheTTL)}
	if label != "" {
		c.byLabel[label] = e
	}
	if id != "" {
		c.byID[id] = e
	}
}

func (s *Service) site(a *App) *Site {
	st := &Site{App: a}
	if a.ActiveDeploymentID != nil {
		st.DeployDir = s.layout.DeployDir(a.ID, *a.ActiveDeploymentID)
	}
	return st
}

// SiteByLabel resolves an app host label. store.ErrNotFound if unknown.
func (s *Service) SiteByLabel(ctx context.Context, label string) (*Site, error) {
	if e, ok := s.cache.get(s.cache.byLabel, label); ok {
		if e.site == nil {
			return nil, store.ErrNotFound
		}
		return e.site, nil
	}
	a, err := appByLabel(ctx, s.st.DB(), label)
	if errors.Is(err, store.ErrNotFound) {
		s.cache.put(label, "", nil)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	st := s.site(a)
	s.cache.put(a.Label, a.ID, st)
	return st, nil
}

// SiteByID resolves an app by id (used to attribute KV and egress).
func (s *Service) SiteByID(ctx context.Context, id string) (*Site, error) {
	if e, ok := s.cache.get(s.cache.byID, id); ok {
		if e.site == nil {
			return nil, store.ErrNotFound
		}
		return e.site, nil
	}
	a, err := appByID(ctx, s.st.DB(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.cache.put("", id, nil)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	st := s.site(a)
	s.cache.put(a.Label, a.ID, st)
	return st, nil
}
