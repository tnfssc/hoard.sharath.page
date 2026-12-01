package livesync

import (
	"context"
	"database/sql"
	"encoding/json"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// ConnectorShapes are the connectors' shapes: connections (metadata only,
// never a credential) and the org's registered OAuth clients (never the
// client secret). Rows match the REST JSON of internal/connectors.
func ConnectorShapes() []Shape {
	return []Shape{
		{Name: "connections", Kind: KindOrg, Tables: []string{"connections"}, Route: routeConnections, Load: loadConnections},
		{Name: "oauth_clients", Kind: KindOrg, Tables: []string{"connector_oauth_clients"}, Load: loadOAuthClients},
	}
}

// routeConnections skips other members' owner connections for non-admins,
// so their ids never reach the stream (not even as deletes).
func routeConnections(c Change, s Scope) (string, Relevance) {
	if s.Role == auth.RoleAdmin {
		return c.RowID, Own
	}
	var r struct {
		OwnerID string `json:"ownerId"`
	}
	_ = json.Unmarshal(c.Row, &r)
	if r.OwnerID == "" || r.OwnerID == s.UserID {
		return c.RowID, Own
	}
	return "", Skip
}

type connAuth struct {
	Type     string `json:"type"`
	Header   string `json:"header,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Username string `json:"username,omitempty"`
}

// connectionRow is connectors.Connection plus the owner's name and email
// (admins list members' connections).
type connectionRow struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Scope       string    `json:"scope"`
	OwnerID     string    `json:"ownerId,omitempty"`
	OwnerName   string    `json:"ownerName,omitempty"`
	OwnerEmail  string    `json:"ownerEmail,omitempty"`
	Name        string    `json:"name"`
	Ref         string    `json:"ref"`
	Kind        string    `json:"kind"`
	BaseURL     string    `json:"baseUrl"`
	Auth        *connAuth `json:"auth,omitempty"`
	OAuthClient string    `json:"oauthClient,omitempty"`
	Scopes      []string  `json:"scopes,omitempty"`
	Status      string    `json:"status"`
	LastError   string    `json:"lastError,omitempty"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   int64     `json:"createdAt"`
	UpdatedAt   int64     `json:"updatedAt"`
	LastUsedAt  *int64    `json:"lastUsedAt"`
}

// connections: the org's connections plus the caller's own; admins also see
// every member's (metadata only), as GET /connectors/connections. The secret
// column is never selected.
func loadConnections(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	all := 0
	if s.Role == auth.RoleAdmin {
		all = 1
	}
	return query(ctx, q, keys, "c.id", `SELECT c.id, c.org_id, c.owner_id, COALESCE(u.name, ''), COALESCE(u.email, ''),
		c.name, c.kind, c.base_url, c.config, c.status, c.last_error, c.created_by, c.created_at, c.updated_at, c.last_used_at
		FROM connections c LEFT JOIN users u ON u.id = c.owner_id AND c.owner_id != ''
		WHERE c.org_id = ? AND (? = 1 OR c.owner_id = '' OR c.owner_id = ?) AND %s ORDER BY c.owner_id, c.name`,
		[]any{s.OrgID, all, s.UserID}, func(rows *sql.Rows) (Row, error) {
			var c connectionRow
			var cfg string
			var used sql.NullInt64
			err := rows.Scan(&c.ID, &c.OrgID, &c.OwnerID, &c.OwnerName, &c.OwnerEmail, &c.Name, &c.Kind, &c.BaseURL, &cfg,
				&c.Status, &c.LastError, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &used)
			var conf struct {
				Auth        *connAuth `json:"auth"`
				OAuthClient string    `json:"oauthClient"`
				Scopes      []string  `json:"scopes"`
			}
			_ = json.Unmarshal([]byte(cfg), &conf)
			c.Auth, c.OAuthClient, c.Scopes, c.LastUsedAt = conf.Auth, conf.OAuthClient, conf.Scopes, nullInt(used)
			c.Scope = "org"
			if c.OwnerID != "" {
				c.Scope = "owner"
			}
			c.Ref = c.Scope + ":" + c.Name
			return Row{c.ID, c}, err
		})
}

type oauthOptions struct {
	ScopeSeparator string            `json:"scopeSeparator,omitempty"`
	AuthParams     map[string]string `json:"authParams,omitempty"`
	TokenAuth      string            `json:"tokenAuth,omitempty"`
}

// oauthClientRow is connectors.OAuthClient (no client secret).
type oauthClientRow struct {
	ID        string       `json:"id"`
	OrgID     string       `json:"orgId"`
	Name      string       `json:"name"`
	Preset    string       `json:"preset,omitempty"`
	AuthURL   string       `json:"authUrl"`
	TokenURL  string       `json:"tokenUrl"`
	BaseURL   string       `json:"baseUrl"`
	Scopes    []string     `json:"scopes"`
	Options   oauthOptions `json:"options"`
	ClientID  string       `json:"clientId"`
	CreatedBy string       `json:"createdBy"`
	CreatedAt int64        `json:"createdAt"`
	UpdatedAt int64        `json:"updatedAt"`
}

// oauth_clients: the org's OAuth apps, readable by every member (they pick
// one to connect their own account). client_secret is never selected.
func loadOAuthClients(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "id", `SELECT id, org_id, name, preset, auth_url, token_url, base_url, scopes, options,
		client_id, created_by, created_at, updated_at FROM connector_oauth_clients WHERE org_id = ? AND %s ORDER BY name`,
		[]any{s.OrgID}, func(rows *sql.Rows) (Row, error) {
			var c oauthClientRow
			var scopes, opts string
			err := rows.Scan(&c.ID, &c.OrgID, &c.Name, &c.Preset, &c.AuthURL, &c.TokenURL, &c.BaseURL, &scopes, &opts,
				&c.ClientID, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
			_ = json.Unmarshal([]byte(scopes), &c.Scopes)
			_ = json.Unmarshal([]byte(opts), &c.Options)
			if c.Scopes == nil {
				c.Scopes = []string{}
			}
			return Row{c.ID, c}, err
		})
}
