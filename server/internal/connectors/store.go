package connectors

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"hoard.sharath.page/server/internal/store"
)

// Kind is how a connection authenticates upstream.
type Kind string

const (
	// KindSecret is a static API key, PAT or bot token.
	KindSecret Kind = "secret"
	// KindOAuth2 is an authorization-code grant with refresh.
	KindOAuth2 Kind = "oauth2"
	// KindComposio is a Composio project API key; calls are pinned to
	// Composio's API and act as a hoard-chosen user_id (composio.go).
	KindComposio Kind = "composio"
	// KindMCP is a remote MCP server (streamable HTTP). Not implemented yet:
	// the schema, API and JS binding reserve it so it can land without a
	// migration.
	KindMCP Kind = "mcp"
)

// AuthConfig says how a static secret is attached to upstream requests.
type AuthConfig struct {
	// Type is "bearer" (Authorization: Bearer <secret>, default), "header"
	// (<Header>: <Prefix><secret>) or "basic" (Username + secret as password).
	Type     string `json:"type"`
	Header   string `json:"header,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Username string `json:"username,omitempty"`
}

// connConfig is the non-secret config column.
type connConfig struct {
	Auth        *AuthConfig `json:"auth,omitempty"`
	OAuthClient string      `json:"oauthClient,omitempty"`
	Scopes      []string    `json:"scopes,omitempty"`
}

// credential is the sealed secret column.
type credential struct {
	Token        string `json:"token,omitempty"`
	AccessToken  string `json:"accessToken,omitempty"`
	RefreshToken string `json:"refreshToken,omitempty"`
	TokenType    string `json:"tokenType,omitempty"`
	ExpiresAt    int64  `json:"expiresAt,omitempty"`
}

// Connection is a stored credential as the API shows it: never the secret.
type Connection struct {
	ID          string      `json:"id"`
	OrgID       string      `json:"orgId"`
	Scope       Scope       `json:"scope"`
	OwnerID     string      `json:"ownerId,omitempty"`
	Name        string      `json:"name"`
	Ref         string      `json:"ref"`
	Kind        Kind        `json:"kind"`
	BaseURL     string      `json:"baseUrl"`
	Auth        *AuthConfig `json:"auth,omitempty"`
	OAuthClient string      `json:"oauthClient,omitempty"`
	Scopes      []string    `json:"scopes,omitempty"`
	Status      string      `json:"status"`
	LastError   string      `json:"lastError,omitempty"`
	CreatedBy   string      `json:"createdBy"`
	CreatedAt   int64       `json:"createdAt"`
	UpdatedAt   int64       `json:"updatedAt"`
	LastUsedAt  *int64      `json:"lastUsedAt"`

	sealed string
}

// Connection statuses.
const (
	StatusReady   = "ready"
	StatusPending = "pending" // OAuth not completed yet
	StatusError   = "error"   // refresh failed or secret unreadable; reconnect
)

const connCols = `id, org_id, owner_id, name, kind, base_url, config, secret, status, last_error, created_by, created_at, updated_at, last_used_at`

func scanConn(row interface{ Scan(...any) error }) (*Connection, error) {
	var c Connection
	var cfg string
	var used sql.NullInt64
	if err := row.Scan(&c.ID, &c.OrgID, &c.OwnerID, &c.Name, &c.Kind, &c.BaseURL, &cfg, &c.sealed, &c.Status,
		&c.LastError, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &used); err != nil {
		return nil, err
	}
	if used.Valid {
		c.LastUsedAt = &used.Int64
	}
	var cc connConfig
	_ = json.Unmarshal([]byte(cfg), &cc)
	c.Auth, c.OAuthClient, c.Scopes = cc.Auth, cc.OAuthClient, cc.Scopes
	c.setRef()
	return &c, nil
}

// setRef derives Scope and Ref ("org:<name>" / "owner:<name>") from OwnerID.
func (c *Connection) setRef() {
	c.Scope = ScopeOrg
	if c.OwnerID != "" {
		c.Scope = ScopeOwner
	}
	c.Ref = string(c.Scope) + ":" + c.Name
}

func (c *Connection) configJSON() string {
	b, _ := json.Marshal(connConfig{Auth: c.Auth, OAuthClient: c.OAuthClient, Scopes: c.Scopes})
	return string(b)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func insertConn(ctx context.Context, q store.Q, c *Connection) error {
	_, err := q.ExecContext(ctx, `INSERT INTO connections (`+connCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		c.ID, c.OrgID, c.OwnerID, c.Name, c.Kind, c.BaseURL, c.configJSON(), c.sealed, c.Status, c.LastError,
		c.CreatedBy, c.CreatedAt, c.UpdatedAt)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return store.ErrConflict
	}
	return err
}

func updateConn(ctx context.Context, q store.Q, c *Connection) error {
	_, err := q.ExecContext(ctx, `UPDATE connections SET base_url = ?, config = ?, secret = ?, status = ?, last_error = ?, updated_at = ?
		WHERE id = ?`, c.BaseURL, c.configJSON(), c.sealed, c.Status, c.LastError, c.UpdatedAt, c.ID)
	return err
}

func connByID(ctx context.Context, q store.Q, orgID, id string) (*Connection, error) {
	c, err := scanConn(q.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE id = ? AND org_id = ?`, id, orgID))
	return c, notFound(err)
}

// connByRef finds org:<name> (ownerID "") or owner:<name> of ownerID.
func connByRef(ctx context.Context, q store.Q, orgID, ownerID, name string) (*Connection, error) {
	c, err := scanConn(q.QueryRowContext(ctx, `SELECT `+connCols+` FROM connections WHERE org_id = ? AND owner_id = ? AND name = ?`,
		orgID, ownerID, name))
	return c, notFound(err)
}

// listConns lists org connections plus ownerID's own; all=true lists every
// member's too (admins).
func listConns(ctx context.Context, q store.Q, orgID, ownerID string, all bool) ([]*Connection, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+connCols+` FROM connections WHERE org_id = ? AND (? = 1 OR owner_id = '' OR owner_id = ?)
		ORDER BY owner_id, name`, orgID, boolInt(all), ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Connection{}
	for rows.Next() {
		c, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// OAuthClient is an org's registered OAuth app, without its secret.
type OAuthClient struct {
	ID        string       `json:"id"`
	OrgID     string       `json:"orgId"`
	Name      string       `json:"name"`
	Preset    string       `json:"preset,omitempty"`
	AuthURL   string       `json:"authUrl"`
	TokenURL  string       `json:"tokenUrl"`
	BaseURL   string       `json:"baseUrl"`
	Scopes    []string     `json:"scopes"`
	Options   OAuthOptions `json:"options"`
	ClientID  string       `json:"clientId"`
	CreatedBy string       `json:"createdBy"`
	CreatedAt int64        `json:"createdAt"`
	UpdatedAt int64        `json:"updatedAt"`

	sealedSecret string
}

const clientCols = `id, org_id, name, preset, auth_url, token_url, base_url, scopes, options, client_id, client_secret, created_by, created_at, updated_at`

func scanClient(row interface{ Scan(...any) error }) (*OAuthClient, error) {
	var c OAuthClient
	var scopes, opts string
	if err := row.Scan(&c.ID, &c.OrgID, &c.Name, &c.Preset, &c.AuthURL, &c.TokenURL, &c.BaseURL, &scopes, &opts,
		&c.ClientID, &c.sealedSecret, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(scopes), &c.Scopes)
	_ = json.Unmarshal([]byte(opts), &c.Options)
	if c.Scopes == nil {
		c.Scopes = []string{}
	}
	return &c, nil
}

func upsertClient(ctx context.Context, q store.Q, c *OAuthClient) error {
	scopes, _ := json.Marshal(c.Scopes)
	opts, _ := json.Marshal(c.Options)
	_, err := q.ExecContext(ctx, `INSERT INTO connector_oauth_clients (`+clientCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET auth_url = excluded.auth_url, token_url = excluded.token_url, base_url = excluded.base_url,
			scopes = excluded.scopes, options = excluded.options, client_id = excluded.client_id,
			client_secret = excluded.client_secret, updated_at = excluded.updated_at`,
		c.ID, c.OrgID, c.Name, c.Preset, c.AuthURL, c.TokenURL, c.BaseURL, string(scopes), string(opts), c.ClientID,
		c.sealedSecret, c.CreatedBy, c.CreatedAt, c.UpdatedAt)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return store.ErrConflict
	}
	return err
}

func clientByName(ctx context.Context, q store.Q, orgID, name string) (*OAuthClient, error) {
	c, err := scanClient(q.QueryRowContext(ctx, `SELECT `+clientCols+` FROM connector_oauth_clients WHERE org_id = ? AND name = ?`, orgID, name))
	return c, notFound(err)
}

func listClients(ctx context.Context, q store.Q, orgID string) ([]*OAuthClient, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+clientCols+` FROM connector_oauth_clients WHERE org_id = ? ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OAuthClient{}
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// deploymentBindings is a deployment_connectors row.
type deploymentBindings struct {
	DeploymentID string
	AppID        string
	OrgID        string
	DeployerID   string
	Manifest     *Manifest
}

func loadDeploymentBindings(ctx context.Context, q store.Q, deployID string) (*deploymentBindings, error) {
	var d deploymentBindings
	var public int
	var raw string
	err := q.QueryRowContext(ctx, `SELECT deployment_id, app_id, org_id, deployer_id, public_data, bindings
		FROM deployment_connectors WHERE deployment_id = ?`, deployID).Scan(&d.DeploymentID, &d.AppID, &d.OrgID,
		&d.DeployerID, &public, &raw)
	if err != nil {
		return nil, notFound(err)
	}
	m := &Manifest{Connectors: map[string]*Binding{}}
	if err := json.Unmarshal([]byte(raw), &m.Connectors); err != nil {
		return nil, err
	}
	for name, b := range m.Connectors {
		if err := b.validate(name); err != nil {
			return nil, err
		}
	}
	m.PublicData = public == 1
	d.Manifest = m
	return &d, nil
}
