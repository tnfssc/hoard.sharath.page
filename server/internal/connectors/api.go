package connectors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// CallbackPath is the OAuth redirect path under api.Prefix.
const CallbackPath = "/connectors/oauth/callback"

// Routes lists the core-API routes (docs/connectors.md).
func (s *Service) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /connectors/presets", Handler: s.listPresets},
		{Pattern: "GET /connectors/oauth-clients", Handler: s.listClients},
		{Pattern: "PUT /connectors/oauth-clients/{name}", Handler: s.putClient},
		{Pattern: "DELETE /connectors/oauth-clients/{name}", Handler: s.deleteClient},
		{Pattern: "GET /connectors/connections", Handler: s.listConnections},
		{Pattern: "POST /connectors/connections", Handler: s.createConnection},
		{Pattern: "GET /connectors/connections/{id}", Handler: s.getConnection},
		{Pattern: "PATCH /connectors/connections/{id}", Handler: s.updateConnection},
		{Pattern: "DELETE /connectors/connections/{id}", Handler: s.deleteConnection},
		{Pattern: "POST /connectors/connections/{id}/authorize", Handler: s.authorize},
		{Pattern: "POST /connectors/connections/{id}/test", Handler: s.testConnection},
		{Pattern: "GET " + CallbackPath, Handler: s.callback},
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

func (s *Service) listPresets(w http.ResponseWriter, r *http.Request) error {
	if _, err := auth.RequireActiveOrg(api.PrincipalOf(r)); err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"presets": Presets, "callbackUrl": s.opts.CallbackURL})
	return nil
}

func (s *Service) listClients(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	cls, err := listClients(r.Context(), s.st.DB(), orgID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"oauthClients": cls, "callbackUrl": s.opts.CallbackURL})
	return nil
}

type clientBody struct {
	Preset       string        `json:"preset"`
	ClientID     string        `json:"clientId"`
	ClientSecret string        `json:"clientSecret"`
	AuthURL      string        `json:"authUrl"`
	TokenURL     string        `json:"tokenUrl"`
	BaseURL      string        `json:"baseUrl"`
	Scopes       []string      `json:"scopes"`
	Options      *OAuthOptions `json:"options"`
}

// putClient creates or replaces an org's OAuth client. Fields left empty
// fall back to the preset (and, on update, to the stored value; the secret
// is kept unless a new one is sent).
func (s *Service) putClient(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	orgID, err := auth.RequireOrgAdmin(p)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if !connName.MatchString(name) {
		return api.Error(http.StatusBadRequest, "invalid", "OAuth client names are lowercase letters, digits and hyphens, starting with a letter.")
	}
	var b clientBody
	if err := api.Decode(r, &b); err != nil {
		return err
	}
	ctx := r.Context()
	now := s.now().UnixMilli()
	cl, err := clientByName(ctx, s.st.DB(), orgID, name)
	created := false
	if errors.Is(err, store.ErrNotFound) {
		created = true
		cl = &OAuthClient{ID: auth.NewID("ocl"), OrgID: orgID, Name: name, CreatedBy: p.UserID, CreatedAt: now, Scopes: []string{}}
		if b.Preset == "" {
			if _, ok := Presets[name]; ok {
				b.Preset = name
			}
		}
	} else if err != nil {
		return err
	}
	if b.Preset != "" {
		pr, ok := Presets[b.Preset]
		if !ok {
			return api.Error(http.StatusBadRequest, "invalid", fmt.Sprintf("Unknown preset %q (github, slack, linear, google).", b.Preset))
		}
		cl.Preset = b.Preset
		if created {
			cl.AuthURL, cl.TokenURL, cl.BaseURL, cl.Scopes, cl.Options = pr.AuthURL, pr.TokenURL, pr.BaseURL, pr.Scopes, pr.Options
		}
	}
	for _, f := range []struct {
		in  string
		dst *string
	}{{b.AuthURL, &cl.AuthURL}, {b.TokenURL, &cl.TokenURL}, {b.BaseURL, &cl.BaseURL}} {
		if f.in != "" {
			*f.dst = f.in
		}
	}
	if b.Scopes != nil {
		cl.Scopes = b.Scopes
	}
	if b.Options != nil {
		if b.Options.TokenAuth != "" && b.Options.TokenAuth != "post" && b.Options.TokenAuth != "basic" {
			return api.Error(http.StatusBadRequest, "invalid", `options.tokenAuth must be "post" or "basic".`)
		}
		cl.Options = *b.Options
	}
	if b.ClientID != "" {
		cl.ClientID = strings.TrimSpace(b.ClientID)
	}
	if cl.ClientID == "" || (created && b.ClientSecret == "") {
		return api.Error(http.StatusBadRequest, "invalid", "clientId and clientSecret are required (register an OAuth app with the provider; its callback URL is "+s.opts.CallbackURL+").")
	}
	for _, u := range []*string{&cl.AuthURL, &cl.TokenURL} {
		if err := s.checkEndpoint(*u); err != nil {
			return err
		}
	}
	if cl.BaseURL, err = s.normalizeBaseURL(cl.BaseURL); err != nil {
		return mapErr(err)
	}
	if b.ClientSecret != "" {
		cl.sealedSecret = s.box.Seal([]byte(b.ClientSecret), cl.ID, "client_secret")
	}
	cl.UpdatedAt = now
	txid, err := s.st.Write(ctx, func(tx store.Tx) error { return upsertClient(ctx, tx, cl) })
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	api.WriteJSON(w, status, map[string]any{"oauthClient": cl, "callbackUrl": s.opts.CallbackURL, "txid": txid})
	return nil
}

func (s *Service) checkEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || (u.Scheme == "http" && s.opts.AllowPrivate)) {
		return api.Error(http.StatusBadRequest, "invalid", "authUrl and tokenUrl must be absolute https URLs (or pick a preset).")
	}
	return nil
}

func (s *Service) deleteClient(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireOrgAdmin(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	ctx := r.Context()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM connector_oauth_clients WHERE org_id = ? AND name = ?`, orgID, r.PathValue("name"))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "txid": txid})
	return nil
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
	Name        string      `json:"name"`
	Scope       Scope       `json:"scope"`
	Kind        Kind        `json:"kind"`
	BaseURL     string      `json:"baseUrl"`
	Auth        *AuthConfig `json:"auth"`
	Secret      string      `json:"secret"`
	OAuthClient string      `json:"oauthClient"`
	Scopes      []string    `json:"scopes"`
	ReturnTo    string      `json:"returnTo"`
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

func validReturnTo(s string) error {
	if s == "" {
		return nil
	}
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsAny(s, "\\\r\n") {
		return api.Error(http.StatusBadRequest, "invalid", "returnTo must be a path on this server, like /connections.")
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
	if err := validReturnTo(b.ReturnTo); err != nil {
		return err
	}
	now := s.now().UnixMilli()
	c := &Connection{ID: newID(), OrgID: orgID, OwnerID: owner, Name: b.Name, Kind: b.Kind, Scopes: b.Scopes,
		CreatedBy: p.UserID, CreatedAt: now, UpdatedAt: now}
	c.setRef()
	ctx := r.Context()
	var cl *OAuthClient
	switch b.Kind {
	case KindSecret:
		if b.OAuthClient != "" || b.Scopes != nil {
			return api.Error(http.StatusBadRequest, "invalid", "oauthClient and scopes apply to oauth2 connections only.")
		}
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
	case KindOAuth2:
		if b.Secret != "" || b.Auth != nil {
			return api.Error(http.StatusBadRequest, "invalid", "secret and auth apply to secret connections only; oauth2 connections get their token by authorizing.")
		}
		if cl, err = clientByName(ctx, s.st.DB(), orgID, b.OAuthClient); errors.Is(err, store.ErrNotFound) {
			return api.Error(http.StatusBadRequest, "oauth_client_not_found",
				fmt.Sprintf("No OAuth client %q in this org. An org admin registers one with PUT /connectors/oauth-clients/{name}.", b.OAuthClient))
		} else if err != nil {
			return err
		}
		c.OAuthClient, c.BaseURL, c.Status = cl.Name, cl.BaseURL, StatusPending
		if b.BaseURL != "" {
			if c.BaseURL, err = s.normalizeBaseURL(b.BaseURL); err != nil {
				return mapErr(err)
			}
		}
	case KindComposio:
		if b.OAuthClient != "" || b.Scopes != nil || b.Auth != nil || b.BaseURL != "" {
			return api.Error(http.StatusBadRequest, "invalid", "composio connections take only a secret (the Composio project API key); hoard pins the API URL and header.")
		}
		if b.Secret == "" {
			return api.Error(http.StatusBadRequest, "invalid", "secret is required (the Composio project API key from the Composio dashboard).")
		}
		c.BaseURL, c.Status = s.composioAPI(), StatusReady
		s.seal(c, &credential{Token: b.Secret})
	case KindMCP:
		return api.Error(http.StatusNotImplemented, "not_supported", "MCP connections aren't supported yet; use a secret, composio or oauth2 connection.")
	default:
		return api.Error(http.StatusBadRequest, "invalid", `kind must be "secret", "composio" or "oauth2".`)
	}
	txid, err := s.st.Write(ctx, func(tx store.Tx) error { return insertConn(ctx, tx, c) })
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return api.Error(http.StatusConflict, "conflict", fmt.Sprintf("A connection %s already exists.", c.Ref))
		}
		return err
	}
	out := map[string]any{"connection": c, "txid": txid}
	if cl != nil {
		u, err := s.authorizeURL(ctx, c, cl, p.UserID, b.ReturnTo)
		if err != nil {
			return err
		}
		out["authorizeUrl"] = u
	}
	api.WriteJSON(w, http.StatusCreated, out)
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
	Scopes  []string    `json:"scopes"`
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
		if b.Auth != nil || b.Scopes != nil {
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
		if b.Scopes != nil {
			return api.Error(http.StatusBadRequest, "invalid", "scopes apply to oauth2 connections only.")
		}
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
	case KindOAuth2:
		if b.Auth != nil || b.Secret != nil {
			return api.Error(http.StatusBadRequest, "invalid", "oauth2 connections get their token by authorizing; use POST .../authorize.")
		}
		if b.Scopes != nil {
			c.Scopes = b.Scopes // takes effect on the next authorize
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_oauth_states WHERE connection_id = ?`, c.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id = ?`, c.ID)
		return err
	})
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "txid": txid})
	return nil
}

type authorizeBody struct {
	ReturnTo string `json:"returnTo"`
}

func (s *Service) authorize(w http.ResponseWriter, r *http.Request) error {
	c, p, err := s.load(r, true, false)
	if err != nil {
		return err
	}
	if c.Kind != KindOAuth2 {
		return api.Error(http.StatusBadRequest, "invalid", "Only oauth2 connections are authorized; update a secret connection's secret instead.")
	}
	var b authorizeBody
	if r.ContentLength != 0 {
		if err := api.Decode(r, &b); err != nil {
			return err
		}
	}
	if err := validReturnTo(b.ReturnTo); err != nil {
		return err
	}
	cl, err := clientByName(r.Context(), s.st.DB(), c.OrgID, c.OAuthClient)
	if errors.Is(err, store.ErrNotFound) {
		return api.Error(http.StatusBadRequest, "oauth_client_not_found", fmt.Sprintf("The org's OAuth client %q no longer exists.", c.OAuthClient))
	}
	if err != nil {
		return err
	}
	u, err := s.authorizeURL(r.Context(), c, cl, p.UserID, b.ReturnTo)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"authorizeUrl": u})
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
	if c.Status == StatusPending {
		return api.Error(http.StatusConflict, "connection_not_ready", "Authorize this connection first.")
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

// callback is where the provider sends the browser back. It answers with a
// redirect to returnTo (adding connection/status/error query parameters) or
// a short text page.
func (s *Service) callback(w http.ResponseWriter, r *http.Request) error {
	p := api.PrincipalOf(r)
	if err := auth.RequireUser(p); err != nil {
		writeText(w, http.StatusUnauthorized, "Sign in to hoard in this browser, then start connecting again.")
		return nil
	}
	q := r.URL.Query()
	providerErr := q.Get("error")
	if d := q.Get("error_description"); d != "" {
		providerErr += ": " + d
	}
	c, returnTo, err := s.Callback(r.Context(), p.UserID, q.Get("state"), q.Get("code"), providerErr)
	var oe *errOAuth
	if err != nil && !errors.As(err, &oe) {
		return err
	}
	if returnTo != "" {
		v := url.Values{}
		if c != nil {
			v.Set("connection", c.Ref)
		}
		if err != nil {
			v.Set("status", "error")
			v.Set("error", oe.msg)
		} else {
			v.Set("status", "connected")
		}
		sep := "?"
		if strings.Contains(returnTo, "?") {
			sep = "&"
		}
		http.Redirect(w, r, returnTo+sep+v.Encode(), http.StatusSeeOther)
		return nil
	}
	if err != nil {
		writeText(w, http.StatusBadRequest, "Connecting failed: "+oe.msg)
		return nil
	}
	writeText(w, http.StatusOK, fmt.Sprintf("Connected %s. You can close this tab.", c.Ref))
	return nil
}

func writeText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	io.WriteString(w, msg+"\n")
}
