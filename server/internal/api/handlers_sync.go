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
	err := s.feed.Serve(w, r, principal(r), func(ctx context.Context) (*auth.Principal, error) {
		return s.resolve(ctx, r)
	})
	switch {
	case errors.Is(err, livesync.ErrUnknownShape):
		return &apiError{http.StatusNotFound, "not_found", "Unknown sync shape."}
	case errors.Is(err, livesync.ErrBadOffset):
		return errInvalid("offset must be a non-negative integer.")
	}
	return err
}
