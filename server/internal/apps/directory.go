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
// every mutation goes through Service, which invalidates). Unknown hosts are
// cached too, so random-host floods don't each cost a query.
const cacheTTL = 5 * time.Second

type cacheEntry struct {
	site *Site // nil = no such app
	exp  time.Time
}

type cache struct {
	mu sync.Mutex
	// byHost is keyed "<label>.<org>" whatever the hostname scheme.
	byHost map[string]cacheEntry
	byID   map[string]cacheEntry
}

func newCache() *cache {
	return &cache{byHost: map[string]cacheEntry{}, byID: map[string]cacheEntry{}}
}

func (c *cache) invalidate() {
	c.mu.Lock()
	c.byHost = map[string]cacheEntry{}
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

func (c *cache) put(host, id string, site *Site) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.byHost) > 10000 {
		c.byHost = map[string]cacheEntry{}
		c.byID = map[string]cacheEntry{}
	}
	e := cacheEntry{site: site, exp: time.Now().Add(cacheTTL)}
	if host != "" {
		c.byHost[host] = e
	}
	if id != "" {
		c.byID[id] = e
	}
}

func hostKey(label, org string) string { return label + "." + org }

func (s *Service) site(a *App) *Site {
	st := &Site{App: a}
	if a.ActiveDeploymentID != nil {
		st.DeployDir = s.layout.DeployDir(a.ID, *a.ActiveDeploymentID)
	}
	return st
}

// SiteByHost resolves the app with label in the org with slug org (the two
// parts of its host, see config.ParseAppHost).
// store.ErrNotFound if unknown.
func (s *Service) SiteByHost(ctx context.Context, label, org string) (*Site, error) {
	key := hostKey(label, org)
	if e, ok := s.cache.get(s.cache.byHost, key); ok {
		if e.site == nil {
			return nil, store.ErrNotFound
		}
		return e.site, nil
	}
	a, err := appByHost(ctx, s.st.DB(), label, org)
	if errors.Is(err, store.ErrNotFound) {
		s.cache.put(key, "", nil)
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	st := s.site(a)
	s.cache.put(key, a.ID, st)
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
	s.cache.put(hostKey(a.Label, a.OrgSlug), a.ID, st)
	return st, nil
}
