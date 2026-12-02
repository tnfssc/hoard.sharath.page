package connectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Routes lists the core-API routes (docs/connectors.md).
func (s *Service) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /connectors/connections", Handler: s.listConnections},
		{Pattern: "POST /connectors/connections", Handler: s.createConnection},
		{Pattern: "GET /connectors/connections/{id}", Handler: s.getConnection},
		{Pattern: "PATCH /connectors/connections/{id}", Handler: s.updateConnection},
		{Pattern: "DELETE /connectors/connections/{id}", Handler: s.deleteConnection},
		{Pattern: "POST /connectors/connections/{id}/test", Handler: s.testConnection},
		{Pattern: "GET /apps/{id}/connectors", Handler: s.appConnectors},
	}
}

func mapErr(err error) error {
	var ue *apps.UserError
	if errors.As(err, &ue) {
		return api.Error(http.StatusBadRequest, ue.Code, ue.Msg)
	}
	return err
}

func (s *Service) listConnections(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	cs, err := listConns(r.Context(), s.st.DB(), orgID, p.UserID, p.Role == auth.RoleAdmin)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"connections": cs})
	return nil
}

type connBody struct {
	Name    string      `json:"name"`
	Scope   Scope       `json:"scope"`
	Kind    Kind        `json:"kind"`
	BaseURL string      `json:"baseUrl"`
	Auth    *AuthConfig `json:"auth"`
	Secret  string      `json:"secret"`
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$`)

func validAuth(a *AuthConfig) error {
	if a == nil {
		return nil
	}
	switch a.Type {
	case "", "bearer":
		a.Type = "bearer"
		a.Header, a.Prefix, a.Username = "", "", ""
	case "header":
		if !headerName.MatchString(a.Header) {
			return api.Error(http.StatusBadRequest, "invalid", `auth.header must be a header name, e.g. "X-Api-Key" or "Authorization".`)
		}
		ck := http.CanonicalHeaderKey(a.Header)
		if (dropRequest[ck] && ck != "Authorization") || strings.HasPrefix(ck, "X-Hoard-") {
			return api.Error(http.StatusBadRequest, "invalid", "auth.header can't be "+ck+".")
		}
		a.Header = ck
		a.Username = ""
	case "basic":
		a.Header, a.Prefix = "", ""
	default:
		return api.Error(http.StatusBadRequest, "invalid", `auth.type must be "bearer", "header" or "basic".`)
	}
	return nil
}

func (s *Service) createConnection(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return err
	}
	var b connBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	if !connName.MatchString(b.Name) {
		return api.Error(http.StatusBadRequest, "invalid", "Connection names are lowercase letters, digits and hyphens, starting with a letter (up to 63).")
	}
	owner := ""
	switch b.Scope {
	case ScopeOrg:
		if _, err := auth.RequireOrgAdmin(p); err != nil {
			return api.Error(http.StatusForbidden, "forbidden", "Only org admins can create org connections; create an owner connection for your own account instead.")
		}
	case ScopeOwner:
		owner = p.UserID
	default:
		return api.Error(http.StatusBadRequest, "invalid", `scope must be "org" or "owner".`)
	}
	now := s.now().UnixMilli()
	c := &Connection{ID: newID(), OrgID: orgID, OwnerID: owner, Name: b.Name, Kind: b.Kind,
		CreatedBy: p.UserID, CreatedAt: now, UpdatedAt: now}
	c.setRef()
	ctx := r.Context()
	switch b.Kind {
	case KindSecret:
		if b.Secret == "" {
			return api.Error(http.StatusBadRequest, "invalid", "secret is required (the API key or token).")
		}
		if c.BaseURL, err = s.normalizeBaseURL(b.BaseURL); err != nil {
			return mapErr(err)
		}
		if b.Auth == nil {
			b.Auth = &AuthConfig{Type: "bearer"}
		}
		if err := validAuth(b.Auth); err != nil {
			return err
		}
		c.Auth, c.Status = b.Auth, StatusReady
		s.seal(c, &credential{Token: b.Secret})
	case KindComposio:
		if b.Auth != nil || b.BaseURL != "" {
			return api.Error(http.StatusBadRequest, "invalid", "composio connections take only a secret (the Composio project API key); hoard pins the API URL and header.")
		}
		if b.Secret == "" {
			return api.Error(http.StatusBadRequest, "invalid", "secret is required (the Composio project API key from the Composio dashboard).")
		}
		c.BaseURL, c.Status = s.composioAPI(), StatusReady
		s.seal(c, &credential{Token: b.Secret})
	case KindMCP:
		return api.Error(http.StatusNotImplemented, "not_supported", "MCP connections aren't supported yet; use a secret or composio connection.")
	default:
		return api.Error(http.StatusBadRequest, "invalid", `kind must be "secret" or "composio".`)
	}
	txid, err := s.st.Write(ctx, func(tx store.Tx) error { return insertConn(ctx, tx, c) })
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return api.Error(http.StatusConflict, "conflict", fmt.Sprintf("A connection %s already exists.", c.Ref))
		}
		return err
	}
	api.WriteJSON(w, http.StatusCreated, map[string]any{"connection": c, "txid": txid})
	return nil
}

// load returns a connection the caller can see; manage additionally
// requires the right to change it (admins for org connections, the owner for
// owner connections; admins may also delete members' connections).
func (s *Service) load(r *http.Request, manage, del bool) (*Connection, *auth.Principal, error) {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireActiveOrg(p)
	if err != nil {
		return nil, nil, err
	}
	c, err := connByID(r.Context(), s.st.DB(), orgID, r.PathValue("id"))
	if err != nil {
		return nil, nil, err
	}
	admin := p.Role == auth.RoleAdmin
	if c.OwnerID != "" && c.OwnerID != p.UserID && !admin {
		return nil, nil, store.ErrNotFound
	}
	if manage {
		ok := (c.OwnerID == "" && admin) || (c.OwnerID != "" && c.OwnerID == p.UserID) || (del && admin)
		if !ok {
			return nil, nil, api.Error(http.StatusForbidden, "forbidden",
				"Only org admins can change org connections, and only its owner can change a member's own connection.")
		}
	}
	return c, p, nil
}

func (s *Service) getConnection(w http.ResponseWriter, r *http.Request) error {
	c, _, err := s.load(r, false, false)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"connection": c})
	return nil
}

type updateBody struct {
	BaseURL *string     `json:"baseUrl"`
	Auth    *AuthConfig `json:"auth"`
	Secret  *string     `json:"secret"`
}

func (s *Service) updateConnection(w http.ResponseWriter, r *http.Request) error {
	c, _, err := s.load(r, true, false)
	if err != nil {
		return err
	}
	var b updateBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	if b.BaseURL != nil {
		if c.Kind == KindComposio {
			return api.Error(http.StatusBadRequest, "invalid", "composio connections are pinned to Composio's API; only the secret can change.")
		}
		if c.BaseURL, err = s.normalizeBaseURL(*b.BaseURL); err != nil {
			return mapErr(err)
		}
	}
	switch c.Kind {
	case KindComposio:
		if b.Auth != nil {
			return api.Error(http.StatusBadRequest, "invalid", "composio connections take only a new secret.")
		}
		if b.Secret != nil {
			if *b.Secret == "" {
				return api.Error(http.StatusBadRequest, "invalid", "secret can't be empty.")
			}
			s.seal(c, &credential{Token: *b.Secret})
			c.Status, c.LastError = StatusReady, ""
		}
	case KindSecret:
		if b.Auth != nil {
			if err := validAuth(b.Auth); err != nil {
				return err
			}
			c.Auth = b.Auth
		}
		if b.Secret != nil {
			if *b.Secret == "" {
				return api.Error(http.StatusBadRequest, "invalid", "secret can't be empty.")
			}
			s.seal(c, &credential{Token: *b.Secret})
			c.Status, c.LastError = StatusReady, ""
		}
	}
	c.UpdatedAt = s.now().UnixMilli()
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error { return updateConn(ctx, tx, c) })
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"connection": c, "txid": txid})
	return nil
}

func (s *Service) deleteConnection(w http.ResponseWriter, r *http.Request) error {
	c, _, err := s.load(r, true, true)
	if err != nil {
		return err
	}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id = ?`, c.ID)
		return err
	})
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "txid": txid})
	return nil
}

type testBody struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// testConnection makes one call with the connection (default GET /) and
// reports the upstream status, never the body.
func (s *Service) testConnection(w http.ResponseWriter, r *http.Request) error {
	c, _, err := s.load(r, true, false)
	if err != nil {
		return err
	}
	var b testBody
	if r.ContentLength != 0 {
		if err := api.Decode(r, &b); err != nil {
			return err
		}
	}
	if b.Method == "" {
		b.Method = http.MethodGet
	}
	b.Method = strings.ToUpper(b.Method)
	if b.Method != http.MethodGet && b.Method != http.MethodHead && b.Method != http.MethodPost {
		return api.Error(http.StatusBadRequest, "invalid", "Test with GET, HEAD or POST.")
	}
	if b.Path == "" {
		b.Path = "/"
		if c.Kind == KindComposio {
			// Project-scoped, so it fails on a wrong key. The test never
			// returns the body.
			b.Path = "/auth_configs?limit=1"
		}
	}
	path, query, _ := strings.Cut(b.Path, "?")
	if _, err := cleanPath(path); err != nil {
		return api.Error(http.StatusBadRequest, "invalid", "path: "+err.Error())
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	start := s.now()
	res, err := s.do(ctx, upstreamCall{conn: c, method: b.Method, path: path, query: query, header: http.Header{}})
	out := map[string]any{"durationMs": s.now().Sub(start).Milliseconds()}
	if err != nil {
		var ce *callError
		if !errors.As(err, &ce) {
			return err
		}
		out["ok"], out["error"] = false, map[string]string{"code": ce.code, "message": ce.msg}
	} else {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		out["ok"], out["status"] = res.StatusCode < 400, res.StatusCode
	}
	api.WriteJSON(w, http.StatusOK, out)
	return nil
}
