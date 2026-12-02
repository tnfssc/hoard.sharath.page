package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"hoard.sharath.page/server/internal/store"
)

// App JSON matches the `apps` rows in the change log (plus url, kvBytes).
type App struct {
	ID                 string          `json:"id"`
	OrgID              string          `json:"orgId"`
	Label              string          `json:"label"`
	Name               string          `json:"name"`
	AccessPolicy       json.RawMessage `json:"accessPolicy"`
	ActiveDeploymentID *string         `json:"activeDeploymentId"`
	KVBytes            int64           `json:"kvBytes"`
	// LogsEnabled turns on function logs (console output and per-request
	// records, see internal/fnlogs). Off by default.
	LogsEnabled bool   `json:"logsEnabled"`
	CreatedBy   string `json:"createdBy"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	URL         string `json:"url,omitempty"`
	// OrgSlug is the owning org's slug, the second label of the app host
	// (<label>.<org>.<APPS_DOMAIN>). Read from orgs, not stored on the app.
	OrgSlug string `json:"-"`
}

// Deployment JSON matches the `deployments` rows in the change log.
type Deployment struct {
	ID        string `json:"id"`
	AppID     string `json:"appId"`
	OrgID     string `json:"orgId"`
	CreatedBy string `json:"createdBy"`
	CreatedAt int64  `json:"createdAt"`
	FileCount int    `json:"fileCount"`
	Size      int64  `json:"size"`
	Status    string `json:"status"`
	Source    string `json:"source"`
	Note      string `json:"note"`
	Active    bool   `json:"active"`
}

// selectApps reads apps with their org's slug; append a WHERE clause on
// apps.* (or orgs.slug).
const selectApps = `SELECT apps.id, apps.org_id, apps.label, apps.name, apps.access_policy, apps.active_deployment_id,
	apps.kv_bytes, apps.logs_enabled, apps.created_by, apps.created_at, apps.updated_at, COALESCE(orgs.slug, '')
	FROM apps LEFT JOIN orgs ON orgs.id = apps.org_id `

func scanApp(row interface{ Scan(...any) error }) (*App, error) {
	var a App
	var policy string
	var active sql.NullString
	if err := row.Scan(&a.ID, &a.OrgID, &a.Label, &a.Name, &policy, &active, &a.KVBytes, &a.LogsEnabled, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt, &a.OrgSlug); err != nil {
		return nil, err
	}
	a.AccessPolicy = json.RawMessage(policy)
	if active.Valid {
		a.ActiveDeploymentID = &active.String
	}
	return &a, nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func insertApp(ctx context.Context, q store.Q, a *App) error {
	_, err := q.ExecContext(ctx, `INSERT INTO apps (id, org_id, label, name, access_policy, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, a.OrgID, a.Label, a.Name, string(a.AccessPolicy), a.CreatedBy, a.CreatedAt, a.UpdatedAt)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return store.ErrConflict
	}
	return err
}

// appInOrg loads an app only if it belongs to orgID, so a caller can never
// reach another tenant's app by guessing its id.
func appInOrg(ctx context.Context, q store.Q, orgID, id string) (*App, error) {
	a, err := scanApp(q.QueryRowContext(ctx, selectApps+`WHERE apps.id = ? AND apps.org_id = ?`, id, orgID))
	return a, notFound(err)
}

// appByHost finds the app served at <label>.<org>.<APPS_DOMAIN>.
func appByHost(ctx context.Context, q store.Q, label, org string) (*App, error) {
	a, err := scanApp(q.QueryRowContext(ctx, selectApps+`WHERE orgs.slug = ? AND apps.label = ?`, org, label))
	return a, notFound(err)
}

func appByID(ctx context.Context, q store.Q, id string) (*App, error) {
	a, err := scanApp(q.QueryRowContext(ctx, selectApps+`WHERE apps.id = ?`, id))
	return a, notFound(err)
}

func listApps(ctx context.Context, q store.Q, orgID string) ([]*App, error) {
	rows, err := q.QueryContext(ctx, selectApps+`WHERE apps.org_id = ? ORDER BY apps.created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func countApps(ctx context.Context, q store.Q, orgID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE org_id = ?`, orgID).Scan(&n)
	return n, err
}

const depCols = `id, app_id, org_id, created_by, created_at, file_count, size, status, source, note`

func scanDeployment(row interface{ Scan(...any) error }) (*Deployment, error) {
	var d Deployment
	err := row.Scan(&d.ID, &d.AppID, &d.OrgID, &d.CreatedBy, &d.CreatedAt, &d.FileCount, &d.Size, &d.Status, &d.Source, &d.Note)
	return &d, err
}

func insertDeployment(ctx context.Context, q store.Q, d *Deployment) error {
	_, err := q.ExecContext(ctx, `INSERT INTO deployments (`+depCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.AppID, d.OrgID, d.CreatedBy, d.CreatedAt, d.FileCount, d.Size, d.Status, d.Source, d.Note)
	return err
}

func deploymentOf(ctx context.Context, q store.Q, appID, id string) (*Deployment, error) {
	d, err := scanDeployment(q.QueryRowContext(ctx, `SELECT `+depCols+` FROM deployments WHERE id = ? AND app_id = ?`, id, appID))
	return d, notFound(err)
}

func listDeployments(ctx context.Context, q store.Q, appID string) ([]*Deployment, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+depCols+` FROM deployments WHERE app_id = ? ORDER BY created_at DESC, id DESC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func setActive(ctx context.Context, q store.Q, appID, deployID string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE apps SET active_deployment_id = ?, updated_at = ? WHERE id = ?`, deployID, now, appID)
	return err
}

// recomputeOrgUsage refreshes the storage and app counters the quota checks
// read. Storage charged = active deployment sizes + KV bytes; rollback history
// is bounded by pruning instead of being charged.
func recomputeOrgUsage(ctx context.Context, q store.Q, orgID string, now int64) error {
	_, err := q.ExecContext(ctx, `UPDATE org_usage SET
		storage_bytes = (SELECT COALESCE(SUM(d.size), 0) FROM apps a JOIN deployments d ON d.id = a.active_deployment_id WHERE a.org_id = ?)
			+ (SELECT COALESCE(SUM(kv_bytes), 0) FROM apps WHERE org_id = ?),
		apps = (SELECT count(*) FROM apps WHERE org_id = ?),
		updated_at = ?
		WHERE org_id = ?`, orgID, orgID, orgID, now, orgID)
	return err
}
