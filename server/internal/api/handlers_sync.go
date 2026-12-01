package api

import (
	"context"
	"errors"
	"net/http"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/livesync"
)

// sync serves GET /sync/{shape}: a snapshot, or with ?offset=N&live=1 an SSE
// tail. Scope comes from the principal only. See docs/core-api.md#live-sync.
func (s *Server) sync(w http.ResponseWriter, r *http.Request) error {
	return syncErr(s.feed.Serve(w, r, principal(r), s.recheck(r)))
}

// syncMux serves GET /sync?live=1&s=shape:offset:scope&...: one SSE stream
// for many shapes, so a browser tab holds one connection.
func (s *Server) syncMux(w http.ResponseWriter, r *http.Request) error {
	return syncErr(s.feed.ServeMux(w, r, principal(r), s.recheck(r)))
}

func (s *Server) recheck(r *http.Request) livesync.Recheck {
	return func(ctx context.Context) (*auth.Principal, error) { return s.resolve(ctx, r) }
}

func syncErr(err error) error {
	switch {
	case errors.Is(err, livesync.ErrUnknownShape):
		return &apiError{http.StatusNotFound, "not_found", "Unknown sync shape."}
	case errors.Is(err, livesync.ErrBadOffset), errors.Is(err, livesync.ErrBadSubscription):
		return errInvalid(err.Error() + ".")
	}
	return err
}
