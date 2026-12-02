package access

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// userSessions lists the user's live app sessions with each app's host.
func (s *Service) userSessions(ctx context.Context, userID string) ([]AppSession, error) {
	list, err := listUserAppSessions(ctx, s.st.DB(), userID, s.now().UnixMilli())
	for i := range list {
		if list[i].appLabel != "" && list[i].orgSlug != "" {
			list[i].AppHost = s.cfg.AppHost(list[i].appLabel, list[i].orgSlug)
		}
	}
	return list, err
}

// Routes are the core-API routes of the access gateway. Per-app policies are
// set through PUT /apps/{id}/access (apps package, validated by
// NormalizePolicy).
func (s *Service) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /access/sessions", Handler: s.listSessions},
		{Pattern: "DELETE /access/sessions", Handler: s.revokeAll},
		{Pattern: "DELETE /access/sessions/{id}", Handler: s.revokeOne},
		{Pattern: "GET /org/access-policy", Handler: s.getOrgPolicy},
		{Pattern: "PUT /org/access-policy", Handler: s.putOrgPolicy},
	}
}

// PolicyAPIError maps a policy validation error to the API error shape.
func PolicyAPIError(err error) error {
	var pe *PolicyError
	if errors.As(err, &pe) {
		return api.Error(http.StatusBadRequest, "invalid_policy", pe.Msg)
	}
	return err
}

// ReadPolicy reads and validates a policy request body.
func ReadPolicy(r *http.Request) (json.RawMessage, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		return nil, api.Error(http.StatusBadRequest, "invalid", "Could not read the request body.")
	}
	p, err := NormalizePolicy(body)
	return p, PolicyAPIError(err)
}

func (s *Service) listSessions(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	list, err := s.userSessions(r.Context(), p.UserID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"sessions": list})
	return nil
}

func (s *Service) revokeOne(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	if _, err := s.st.Write(r.Context(), func(tx store.Tx) error {
		return deleteUserAppSession(r.Context(), tx, p.UserID, r.PathValue("id"))
	}); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *Service) revokeAll(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	if _, err := s.st.Write(r.Context(), func(tx store.Tx) error {
		return RevokeUser(r.Context(), tx, p.UserID)
	}); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (s *Service) getOrgPolicy(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	p, err := OrgDefaultPolicy(r.Context(), s.st.DB(), orgID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"accessPolicy": p})
	return nil
}

func (s *Service) putOrgPolicy(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireOrgAdmin(p)
	if err != nil {
		return err
	}
	pol, err := ReadPolicy(r)
	if err != nil {
		return err
	}
	txid, err := s.st.Write(r.Context(), func(tx store.Tx) error {
		return setOrgDefaultPolicy(r.Context(), tx, orgID, pol, p.UserID, s.now().UnixMilli())
	})
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"accessPolicy": pol, "txid": txid})
	return nil
}
