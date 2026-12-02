// Package connectors lets tenant functions call third-party APIs (Slack,
// Linear, GitHub, any REST API) with credentials hoard holds. Functions call
// env.CONNECTORS.<name>.fetch(path, init); the runtime shim forwards that to
// hoard's internal endpoint, which checks the deployment's hoard.json binding,
// injects the credential, pins the request to the connection's base URL and
// streams the answer back. Tokens never enter the isolate.
package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

// TokenVerifier checks the per-(app, deployment) credential the runtime shim
// sends (egress.Signer implements it).
type TokenVerifier interface {
	CheckConnectorsToken(token string) (appID, deployID string, ok bool)
}

// Options configures the service.
type Options struct {
	Store *store.Store
	Box   *Box
	// CallbackURL is where providers send users back after consent:
	// <BASE_URL>/_hoard/api/v1/connectors/oauth/callback.
	CallbackURL string
	Tokens      TokenVerifier
	// AppPolicy returns an app's org and stored access policy.
	AppPolicy func(ctx context.Context, appID string) (orgID string, policy json.RawMessage, err error)
	// App returns an app of the org (store.ErrNotFound otherwise).
	App func(ctx context.Context, orgID, appID string) (*apps.App, error)
	// OnUsage meters one upstream call (bytes in both directions).
	OnUsage func(orgID, appID string, bytes int64)
	// AllowPrivate lets connections reach loopback/private addresses. For
	// local development and tests only (CONNECTORS_ALLOW_PRIVATE=1).
	AllowPrivate bool
	// ComposioBaseURL is the Composio API origin composio connections are
	// pinned to (default config.DefaultComposioBaseURL).
	ComposioBaseURL string
}

// Service owns connections, OAuth flows, deploy-time binding checks and the
// runtime proxy.
type Service struct {
	opts     Options
	st       *store.Store
	box      *Box
	upstream *http.Client
	now      func() time.Time

	refreshMu  sync.Mutex
	refreshing map[string]*sync.Mutex

	cacheMu sync.Mutex
	cache   map[string]cachedBindings

	usedMu sync.Mutex
	used   map[string]time.Time

	viewers viewerTokens
}

type cachedBindings struct {
	d   *deploymentBindings // nil = deployment declares no connectors
	exp time.Time
}

// New builds the service.
func New(opts Options) *Service {
	s := &Service{opts: opts, st: opts.Store, box: opts.Box, now: time.Now,
		refreshing: map[string]*sync.Mutex{}, cache: map[string]cachedBindings{}, used: map[string]time.Time{},
		viewers: viewerTokens{m: map[string]viewerGrant{}}}
	if s.opts.ComposioBaseURL == "" {
		s.opts.ComposioBaseURL = config.DefaultComposioBaseURL
	}
	s.upstream = newUpstreamClient(opts.AllowPrivate)
	return s
}

// UserError builds a deploy/API validation error.
func userErr(code, format string, args ...any) error {
	return &apps.UserError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// IsPublic reports whether an access policy lets anyone in. Anything but an
// explicit non-public mode counts as public, so an unknown or broken policy
// never unlocks connector data by accident.
func IsPublic(policy json.RawMessage) bool {
	var p struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(policy, &p); err != nil {
		return true
	}
	return p.Mode == "" || p.Mode == "public"
}

// ReadManifest reads hoard.json from a deployment tree; nil when absent.
func ReadManifest(dir string) (*Manifest, error) {
	f, err := os.Open(filepath.Join(dir, ManifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, merr("hoard.json must be a regular file.")
	}
	if info.Size() > maxManifestBytes {
		return nil, merr("hoard.json is larger than 64 KB.")
	}
	b := make([]byte, info.Size())
	if _, err := io.ReadFull(f, b); err != nil {
		return nil, err
	}
	return ParseManifest(b)
}

// CheckDeploy is the apps deploy hook: it validates hoard.json, checks every
// referenced connection exists for this org/deployer, requires the public-data
// acknowledgement on public apps, and records the bindings for the runtime.
func (s *Service) CheckDeploy(ctx context.Context, tx store.Tx, d apps.DeployCheck) error {
	m, err := ReadManifest(d.Dir)
	var me *ManifestError
	if errors.As(err, &me) {
		return userErr("invalid_manifest", "%s", me.Msg)
	}
	if err != nil {
		return err
	}
	if m == nil || len(m.Connectors) == 0 {
		return nil
	}
	if IsPublic(d.App.AccessPolicy) && !m.PublicData {
		return userErr("public_data_required",
			`This app is public (no access policy) and hoard.json declares connectors, so anyone on the internet could read what they return. Protect the app with an access policy, or add "publicData": true to hoard.json to acknowledge it.`)
	}
	var missing []string
	for _, ref := range m.Refs() {
		scope, name, _ := strings.Cut(ref, ":")
		owner := ""
		if Scope(scope) == ScopeOwner {
			owner = d.UserID
		}
		c, err := connByRef(ctx, tx, d.App.OrgID, owner, name)
		if errors.Is(err, store.ErrNotFound) {
			missing = append(missing, ref)
			continue
		} else if err != nil {
			return err
		}
		for bn, b := range m.Connectors {
			if b.Connection == ref && b.As != "" && c.Kind != KindComposio {
				return userErr("invalid_manifest", `hoard.json: connectors.%s.as applies to composio connections only; %s is a %s connection.`, bn, ref, c.Kind)
			}
		}
	}
	if len(missing) > 0 {
		return userErr("connection_not_found",
			"hoard.json uses connections that don't exist: %s. Org connections (org:<name>) are created by an org admin; owner connections (owner:<name>) must exist in the deploying member's own account. See POST /_hoard/api/v1/connectors/connections.",
			strings.Join(missing, ", "))
	}
	raw, _ := json.Marshal(m.Connectors)
	public := 0
	if m.PublicData {
		public = 1
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO deployment_connectors (deployment_id, app_id, org_id, deployer_id, public_data, bindings)
		VALUES (?, ?, ?, ?, ?, ?)`, d.DeploymentID, d.App.ID, d.App.OrgID, d.UserID, public, string(raw))
	return err
}

func (s *Service) bindings(ctx context.Context, deployID string) (*deploymentBindings, error) {
	s.cacheMu.Lock()
	c, ok := s.cache[deployID]
	s.cacheMu.Unlock()
	if ok && s.now().Before(c.exp) {
		return c.d, nil
	}
	d, err := loadDeploymentBindings(ctx, s.st.DB(), deployID)
	if errors.Is(err, store.ErrNotFound) {
		d, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	if len(s.cache) > 10000 {
		s.cache = map[string]cachedBindings{}
	}
	s.cache[deployID] = cachedBindings{d: d, exp: s.now().Add(10 * time.Second)}
	s.cacheMu.Unlock()
	return d, nil
}

// touch records last use at most once a minute per connection.
func (s *Service) touch(id string) {
	now := s.now()
	s.usedMu.Lock()
	if t, ok := s.used[id]; ok && now.Sub(t) < time.Minute {
		s.usedMu.Unlock()
		return
	}
	if len(s.used) > 10000 {
		s.used = map[string]time.Time{}
	}
	s.used[id] = now
	s.usedMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.st.Write(ctx, func(tx store.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE connections SET last_used_at = ? WHERE id = ?`, now.UnixMilli(), id)
			return err
		}); err != nil {
			slog.Debug("connector last_used", "err", err)
		}
	}()
}

// credential decrypts a connection's secret, refreshing OAuth tokens that
// expire within a minute (or always, with force).
func (s *Service) credential(ctx context.Context, c *Connection, force bool) (*credential, error) {
	cred, err := s.open(c)
	if err != nil {
		return nil, err
	}
	if c.Kind != KindOAuth2 || !(force || cred.expiring(s.now())) {
		return cred, nil
	}
	if cred.RefreshToken == "" {
		if force || (cred.ExpiresAt != 0 && s.now().UnixMilli() >= cred.ExpiresAt) {
			return nil, &callError{http.StatusConflict, "connection_expired",
				fmt.Sprintf("Connection %s has expired and has no refresh token; its owner must reconnect it.", c.Ref)}
		}
		return cred, nil
	}
	s.refreshMu.Lock()
	m, ok := s.refreshing[c.ID]
	if !ok {
		m = &sync.Mutex{}
		s.refreshing[c.ID] = m
	}
	s.refreshMu.Unlock()
	m.Lock()
	defer m.Unlock()
	// Someone else may have refreshed while we waited.
	fresh, err := connByID(ctx, s.st.DB(), c.OrgID, c.ID)
	if err != nil {
		return nil, err
	}
	if fresh.sealed != c.sealed {
		*c = *fresh
		if cred, err = s.open(c); err != nil {
			return nil, err
		}
		if !cred.expiring(s.now()) {
			return cred, nil
		}
	}
	return s.refresh(ctx, c, cred)
}

func (cr *credential) expiring(now time.Time) bool {
	return cr.ExpiresAt != 0 && now.Add(time.Minute).UnixMilli() >= cr.ExpiresAt
}

func (s *Service) open(c *Connection) (*credential, error) {
	if c.sealed == "" {
		return nil, &callError{http.StatusConflict, "connection_not_ready",
			fmt.Sprintf("Connection %s has no credential yet; authorize it first.", c.Ref)}
	}
	pt, err := s.box.Open(c.sealed, c.ID, "secret")
	if err != nil {
		return nil, &callError{http.StatusConflict, "connection_unreadable",
			fmt.Sprintf("Connection %s can't be decrypted (the server secret changed); its owner must update the secret or reconnect it.", c.Ref)}
	}
	var cred credential
	if err := json.Unmarshal(pt, &cred); err != nil {
		return nil, err
	}
	return &cred, nil
}

func (s *Service) seal(c *Connection, cred *credential) {
	b, _ := json.Marshal(cred)
	c.sealed = s.box.Seal(b, c.ID, "secret")
}

// saveCredential stores a new credential and status for c.
func (s *Service) saveCredential(ctx context.Context, c *Connection, cred *credential, status, lastErr string) error {
	if cred != nil {
		s.seal(c, cred)
	}
	c.Status, c.LastError, c.UpdatedAt = status, lastErr, s.now().UnixMilli()
	_, err := s.st.Write(ctx, func(tx store.Tx) error { return updateConn(ctx, tx, c) })
	return err
}

func hashState(state string) string {
	sum := sha256.Sum256([]byte(state))
	return hex.EncodeToString(sum[:])
}

// normalizeBaseURL validates a connection's API base: absolute https (http
// only with AllowPrivate), no credentials, query or fragment; trailing slash
// trimmed.
func (s *Service) normalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", userErr("invalid", "baseUrl must be an absolute URL like https://api.example.com.")
	}
	if u.Scheme == "http" && !s.opts.AllowPrivate {
		return "", userErr("invalid", "baseUrl must use https.")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", userErr("invalid", "baseUrl may not contain credentials, a query or a fragment.")
	}
	if u.Path != "" {
		if _, err := cleanPath(u.EscapedPath()); err != nil {
			return "", userErr("invalid", "baseUrl path: %v.", err)
		}
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

func newID() string { return auth.NewID("con") }
