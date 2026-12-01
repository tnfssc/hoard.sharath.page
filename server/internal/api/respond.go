package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

// apiError is the one error shape the core API returns:
// {"error": {"code": "...", "message": "..."}}. Codes are stable; messages
// are human-readable and safe to show.
type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func errInvalid(msg string) error { return &apiError{http.StatusBadRequest, "invalid", msg} }
func errForbidden(msg string) error {
	return &apiError{http.StatusForbidden, "forbidden", msg}
}
func errConflict(msg string) error { return &apiError{http.StatusConflict, "conflict", msg} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

// writeErr maps known errors to codes and hides everything else.
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	var qe *quota.ExceededError
	switch {
	case errors.As(err, &ae):
	case errors.Is(err, auth.ErrUnauthenticated):
		ae = &apiError{http.StatusUnauthorized, "unauthenticated", err.Error()}
	case errors.Is(err, auth.ErrBanned):
		ae = &apiError{http.StatusForbidden, "banned", err.Error()}
	case errors.Is(err, auth.ErrNoActiveOrg):
		ae = &apiError{http.StatusConflict, "no_active_org", "Select or create an organization first."}
	case errors.Is(err, auth.ErrOrgAdmin), errors.Is(err, auth.ErrPlatformAdmin):
		ae = &apiError{http.StatusForbidden, "forbidden", err.Error()}
	case errors.Is(err, store.ErrNotFound):
		ae = &apiError{http.StatusNotFound, "not_found", "Not found."}
	case errors.Is(err, store.ErrConflict):
		ae = &apiError{http.StatusConflict, "conflict", "That already exists."}
	case errors.As(err, &qe):
		ae = &apiError{http.StatusForbidden, "quota_exceeded", qe.Error()}
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		ae = &apiError{http.StatusInternalServerError, "internal", "Something went wrong. Try again."}
	}
	writeJSON(w, ae.Status, map[string]any{"error": ae})
}

const maxBody = 64 << 10

// decode reads a small JSON body and rejects unknown fields so typos in
// clients fail loudly.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errInvalid("Request body must be valid JSON: " + err.Error())
	}
	return nil
}
