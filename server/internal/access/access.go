// Package access is hoard's Cloudflare-Access-style gateway: per-app
// policies (public, org members, allowlist), a Pomerium-style per-host
// sign-in handshake between the control plane and each app host, DB-backed
// revocable app sessions, and a signed identity header for functions.
//
// Flow (see docs/access.md): a protected app host without a valid app
// session sets a state cookie and redirects to the control host's
// /_hoard/access/authorize, which needs a control-plane session, evaluates
// the policy and redirects back to <app host>/.hoard/callback with a
// single-use code bound to that app and state. The callback checks the state
// cookie, redeems the code in-process and sets a host-only app cookie.
package access

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

// App is what a checker needs to decide.
type App struct {
	ID     string
	OrgID  string
	Label  string
	Name   string
	Policy json.RawMessage // as stored, e.g. {"mode":"public"}
}

// Checker decides whether r may reach app. When it returns false it must have
// written the response (login redirect, 403...). It may add identity headers
// to r when it lets the request through.
type Checker interface {
	Check(w http.ResponseWriter, r *http.Request, app App) bool
}

// AllowAll lets every request through (tests that don't exercise access).
type AllowAll struct{}

func (AllowAll) Check(http.ResponseWriter, *http.Request, App) bool { return true }

// SessionTTL is how long an app session lasts. When it ends while the
// control-plane session is alive, the handshake re-runs as an invisible
// redirect bounce.
const SessionTTL = 24 * time.Hour

// Options wires the gateway to the rest of the binary.
type Options struct {
	Cfg    config.Config
	Store  *store.Store
	Core   *api.Server
	Secret []byte
	// LookupLabel finds an app by its host label; store.ErrNotFound if none.
	LookupLabel func(ctx context.Context, label string) (App, error)
	// AppURL is an app's public base URL ("https://todo.apps.example.com/").
	AppURL func(label string) string
}

// Service is the access gateway: Check for app hosts, ControlHandler for the
// control host, Routes for the core API.
type Service struct {
	cfg    config.Config
	st     *store.Store
	core   *api.Server
	keys   *keys
	lookup func(ctx context.Context, label string) (App, error)
	appURL func(label string) string
	codes  *codeStore
	cache  *sessionCache
	now    func() time.Time
}

func New(o Options) (*Service, error) {
	k, err := deriveKeys(o.Secret)
	if err != nil {
		return nil, err
	}
	s := &Service{cfg: o.Cfg, st: o.Store, core: o.Core, keys: k, lookup: o.LookupLabel, appURL: o.AppURL,
		codes: newCodeStore(), cache: newSessionCache(), now: time.Now}
	o.Core.OnRevokeUser(func(ctx context.Context, tx store.Tx, userID string) error {
		return RevokeUser(ctx, tx, userID)
	})
	return s, nil
}

// Run sweeps expired codes and app sessions until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for i := 0; ; i++ {
		s.codes.sweep(s.now())
		if i%6 == 0 {
			if _, err := s.st.Write(ctx, func(tx store.Tx) error {
				return deleteExpiredAppSessions(ctx, tx, s.now().UnixMilli())
			}); err != nil && ctx.Err() == nil {
				slog.Warn("access janitor", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Cookie names. Every hoard cookie is host-only; __Host- (which forbids a
// Domain attribute, so siblings can't toss or shadow it) needs a secure
// origin, so plain-http dev hosts use the bare names.
const (
	appCookie   = "hoard_app"
	stateCookie = "hoard_state_"
	hostPrefix  = "__Host-"
)

// IsHoardCookie reports whether a cookie name belongs to hoard (control
// session, app session, handshake state). The gateway strips these before
// tenant code sees a request.
func IsHoardCookie(name string) bool {
	n := strings.TrimPrefix(strings.TrimPrefix(name, hostPrefix), "__Secure-")
	return n == "hoard_session" || n == appCookie || strings.HasPrefix(n, stateCookie)
}

func cookieName(base string, secure bool) string {
	if secure {
		return hostPrefix + base
	}
	return base
}

// secure reports the request's effective scheme: X-Forwarded-Proto from a
// trusted proxy, else TLS on the connection, else BASE_URL's scheme.
func (s *Service) secure(r *http.Request) bool {
	if s.cfg.TrustedPeer(r.RemoteAddr) {
		if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
			first, _, _ := strings.Cut(p, ",")
			return strings.EqualFold(strings.TrimSpace(first), "https")
		}
	}
	if r.TLS != nil {
		return true
	}
	return s.cfg.Secure()
}

// clientIP is the visitor's address: CF-Connecting-IP or the last
// X-Forwarded-For hop when the peer is a trusted proxy, else the peer.
func (s *Service) clientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if i := strings.LastIndexByte(peer, ':'); i > 0 {
		peer = strings.Trim(peer[:i], "[]")
	}
	if s.cfg.TrustedPeer(r.RemoteAddr) {
		if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
			return ip
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	return peer
}

func (s *Service) appHost(label string) string { return label + "." + s.cfg.AppsDomain }
