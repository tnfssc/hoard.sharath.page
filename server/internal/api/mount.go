package api

import (
	"net/http"

	"hoard.sharath.page/server/internal/auth"
)

// Route is a core-API route contributed by another package (the data plane's
// /apps routes, later /domains, /connectors). Mounted routes sit behind the
// same CSRF check and principal resolution as the built-in ones, and their
// errors go through the same mapping (quota, not-found, auth...).
type Route struct {
	// Pattern is "METHOD /path" relative to Prefix, e.g. "GET /apps/{id}".
	Pattern string
	Handler func(http.ResponseWriter, *http.Request) error
}

// Mount adds routes. Call it before Handler.
func (s *Server) Mount(routes ...Route) { s.extra = append(s.extra, routes...) }

// PrincipalOf returns the caller resolved by the API middleware, or nil.
func PrincipalOf(r *http.Request) *auth.Principal { return principal(r) }

// Resolve re-reads the caller from r's credentials without side effects, for
// long-lived streams that must notice a sign-out, revoked key or org switch.
func (s *Server) Resolve(r *http.Request) (*auth.Principal, error) { return s.resolve(r.Context(), r) }

// Error builds an API error with a stable code and a user-safe message.
func Error(status int, code, message string) error { return &apiError{status, code, message} }

// WriteJSON writes v as the response body.
func WriteJSON(w http.ResponseWriter, status int, v any) { writeJSON(w, status, v) }

// Decode reads a small JSON body, rejecting unknown fields.
func Decode(r *http.Request, v any) error { return decode(r, v) }
