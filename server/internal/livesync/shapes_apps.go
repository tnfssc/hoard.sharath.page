package livesync

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/store"
)

// UsageWindowDays is how many UTC days (today included) the usage_daily
// shape holds. Older rows stay in the table and the REST API.
const UsageWindowDays = 31

// AppShapes are the data-plane shapes: tenant apps, their deployments and
// daily usage, plus the platform-wide app list.
//
// usage_daily rows change on every metering flush, but only a throttled
// published_at bump is logged (0006_usage_live.sql, metering.PublishEvery),
// so live usage costs about one log row per active app per minute.
func AppShapes(env Env) []Shape {
	return []Shape{
		{Name: "apps", Kind: KindOrg, Tables: []string{"apps", "usage_daily"}, Route: routeAppUsage, Load: env.loadApps},
		{Name: "deployments", Kind: KindOrg, Tables: []string{"deployments"}, Load: loadDeployments},
		{Name: "usage_daily", Kind: KindOrg, Tables: []string{"usage_daily"}, Load: env.loadUsageDaily},
		{Name: "admin_apps", Kind: KindPlatform, Tables: []string{"apps", "usage_daily"}, Route: routeAppUsage, Load: env.loadAdminApps},
	}
}

// usage_daily changes are keyed "<appId>/<day>": refresh that app's row
// (today's counters). Its own deletes come from the apps table.
func routeAppUsage(c Change, _ Scope) (string, Relevance) {
	if c.Table == "usage_daily" {
		app, _, _ := strings.Cut(c.RowID, "/")
		return app, Refresh
	}
	return c.RowID, Own
}

type activeDeployment struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Size      int64  `json:"size"`
	FileCount int64  `json:"fileCount"`
}

// todayUsage is an app's counters for the current UTC day.
type todayUsage struct {
	Requests       int64 `json:"requests"`
	StaticRequests int64 `json:"staticRequests"`
	CPUMs          int64 `json:"cpuMs"`
	EgressBytes    int64 `json:"egressBytes"`
}

// appRow matches the REST App JSON (apps.App) plus the active deployment's
// summary and today's usage. kvBytes is not logged (it churns per KV write),
// so it is as fresh as the row's last other change.
type appRow struct {
	ID                 string            `json:"id"`
	OrgID              string            `json:"orgId"`
	Label              string            `json:"label"`
	Name               string            `json:"name"`
	AccessPolicy       json.RawMessage   `json:"accessPolicy"`
	ActiveDeploymentID *string           `json:"activeDeploymentId"`
	ActiveDeployment   *activeDeployment `json:"activeDeployment"`
	KVBytes            int64             `json:"kvBytes"`
	LogsEnabled        bool              `json:"logsEnabled"`
	CreatedBy          string            `json:"createdBy"`
	CreatedAt          int64             `json:"createdAt"`
	UpdatedAt          int64             `json:"updatedAt"`
	URL                string            `json:"url"`
	Today              todayUsage        `json:"today"`
}

const appRowSQL = `SELECT a.id, a.org_id, a.label, a.name, a.access_policy, a.active_deployment_id, a.kv_bytes, a.logs_enabled,
	a.created_by, a.created_at, a.updated_at, d.created_at, d.size, d.file_count,
	COALESCE(u.requests, 0), COALESCE(u.static_requests, 0), COALESCE(u.cpu_ms, 0), COALESCE(u.egress_bytes, 0),
	COALESCE(o.slug, '')
	FROM apps a
	LEFT JOIN orgs o ON o.id = a.org_id
	LEFT JOIN deployments d ON d.id = a.active_deployment_id
	LEFT JOIN usage_daily u ON u.org_id = a.org_id AND u.app_id = a.id AND u.day = ?
	WHERE `

func (env Env) scanApp(rows *sql.Rows) (Row, error) {
	var a appRow
	var policy string
	var active sql.NullString
	var depAt, depSize, depFiles sql.NullInt64
	var org string
	err := rows.Scan(&a.ID, &a.OrgID, &a.Label, &a.Name, &policy, &active, &a.KVBytes, &a.LogsEnabled, &a.CreatedBy, &a.CreatedAt,
		&a.UpdatedAt, &depAt, &depSize, &depFiles,
		&a.Today.Requests, &a.Today.StaticRequests, &a.Today.CPUMs, &a.Today.EgressBytes, &org)
	a.AccessPolicy = json.RawMessage(policy)
	if active.Valid {
		a.ActiveDeploymentID = &active.String
		if depAt.Valid {
			a.ActiveDeployment = &activeDeployment{ID: active.String, CreatedAt: depAt.Int64, Size: depSize.Int64, FileCount: depFiles.Int64}
		}
	}
	if env.AppURL != nil {
		a.URL = env.AppURL(a.Label, org)
	}
	return Row{a.ID, a}, err
}

func (env Env) today() string { return env.Now().UTC().Format(time.DateOnly) }

func (env Env) loadApps(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "a.id", appRowSQL+`a.org_id = ? AND %s ORDER BY a.created_at DESC`,
		[]any{env.today(), s.OrgID}, env.scanApp)
}

// admin_apps: every org's apps. Org names come from admin_orgs (join on orgId).
func (env Env) loadAdminApps(ctx context.Context, q store.Q, _ Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "a.id", appRowSQL+`%s ORDER BY a.created_at DESC`, []any{env.today()}, env.scanApp)
}

// deployments: ready (activatable) deployments of the org's apps. Pruning
// flips a row to 'pruned', which the feed sends as a delete, so the shape
// stays bounded (about KeepDeployments + 1 per app). Which one is active is
// the app row's activeDeploymentId.
var loadDeployments = OrgSQL("deployments", "deployments", "id", `SELECT id, json_object('id', id, 'appId', app_id,
	'orgId', org_id, 'createdBy', created_by, 'createdAt', created_at, 'fileCount', file_count, 'size', size,
	'status', status, 'source', source, 'note', note)
	FROM deployments WHERE org_id = ? AND status = 'ready' AND %s ORDER BY created_at DESC`).Load

type usageDailyRow struct {
	AppID          string `json:"appId"`
	Day            string `json:"day"`
	Requests       int64  `json:"requests"`
	StaticRequests int64  `json:"staticRequests"`
	WallMs         int64  `json:"wallMs"`
	CPUMs          int64  `json:"cpuMs"`
	EgressBytes    int64  `json:"egressBytes"`
	Subrequests    int64  `json:"subrequests"`
}

// usage_daily: the org's per-app daily counters for the last
// UsageWindowDays, keyed "<appId>/<day>".
func (env Env) loadUsageDaily(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	since := env.Now().UTC().AddDate(0, 0, -(UsageWindowDays - 1)).Format(time.DateOnly)
	return query(ctx, q, keys, "app_id || '/' || day", `SELECT app_id, day, requests, static_requests, wall_ms,
		cpu_ms, egress_bytes, subrequests FROM usage_daily WHERE org_id = ? AND day >= ? AND %s ORDER BY day, app_id`,
		[]any{s.OrgID, since}, func(rows *sql.Rows) (Row, error) {
			var u usageDailyRow
			err := rows.Scan(&u.AppID, &u.Day, &u.Requests, &u.StaticRequests, &u.WallMs, &u.CPUMs, &u.EgressBytes, &u.Subrequests)
			return Row{u.AppID + "/" + u.Day, u}, err
		})
}
