package connectors

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

// Setup builds the service from config, registers its deploy hook on the
// apps service and its routes on the core API. onUsage meters upstream calls.
func Setup(cfg config.Config, st *store.Store, svc *apps.Service, core *api.Server, tokens TokenVerifier,
	onUsage func(orgID, appID string, bytes int64)) (*Service, error) {
	secret, err := LoadSecret(cfg.DataDir, os.Getenv)
	if err != nil {
		return nil, err
	}
	box, err := NewBox(secret)
	if err != nil {
		return nil, err
	}
	if cfg.Connectors.AllowPrivate {
		slog.Warn("CONNECTORS_ALLOW_PRIVATE=1: connections may reach loopback and private addresses; use only for development")
	}
	s := New(Options{
		Store:       st,
		Box:         box,
		CallbackURL: cfg.BaseURL.String() + api.Prefix + CallbackPath,
		Tokens:      tokens,
		AppPolicy: func(ctx context.Context, appID string) (string, json.RawMessage, error) {
			site, err := svc.SiteByID(ctx, appID)
			if err != nil {
				return "", nil, err
			}
			return site.App.OrgID, site.App.AccessPolicy, nil
		},
		App:             svc.Get,
		OnUsage:         onUsage,
		AllowPrivate:    cfg.Connectors.AllowPrivate,
		ComposioBaseURL: cfg.Connectors.ComposioBaseURL,
	})
	svc.OnDeploy(s.CheckDeploy)
	core.Mount(s.Routes()...)
	return s, nil
}

// WithInternal routes hoard.internal/connectors/* to the service and
// everything else to next (KV, events).
func (s *Service) WithInternal(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/connectors/", s.Internal())
	mux.Handle("/", next)
	return mux
}
