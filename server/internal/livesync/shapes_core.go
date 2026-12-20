package livesync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

// Env carries the config some rows are computed from, so synced rows match
// the REST JSON exactly.
type Env struct {
	BaseURL       string
	IsAdminEmail  func(email string) bool
	QuotaDefaults quota.Limits
	Now           func() time.Time
	// AppURL is an app's public URL from its label and org slug ("" when app
	// hosting is off).
	AppURL func(label, org string) string
	// FileURL builds a standalone file's public share URL.
	FileURL func(id, filename string) string
}

// CoreShapes are the control-plane shapes; AppShapes holds the data plane's.
func CoreShapes(env Env) []Shape {
	return []Shape{
		// Org-scoped.
		{Name: "members", Kind: KindOrg, Tables: []string{"members"}, Load: loadMembers},
		{Name: "invitations", Kind: KindOrgAdmin, Tables: []string{"invitations"}, Load: env.loadInvitations},
		{Name: "api_keys", Kind: KindOrg, Tables: []string{"api_keys"}, Load: loadAPIKeys},
		{Name: "org_quotas", Kind: KindOrg, Tables: []string{"org_quotas"}, Load: env.loadOrgQuotas},
		{Name: "usage", Kind: KindOrg, Tables: []string{"org_usage"}, Load: loadUsage},
		// User-scoped.
		{Name: "my_orgs", Kind: KindUser, Tables: []string{"orgs", "members"}, Route: routeMyOrgs, Load: loadMyOrgs},
		// Platform admin.
		{Name: "admin_users", Kind: KindPlatform, Tables: []string{"users", "members"}, Route: routeAdminUsers, Load: env.loadAdminUsers},
		{Name: "admin_orgs", Kind: KindPlatform, Tables: []string{"orgs", "members", "org_usage"}, Route: routeByOrg, Load: loadAdminOrgs},
		{Name: "admin_org_quotas", Kind: KindPlatform, Tables: []string{"org_quotas"}, Load: env.loadAdminOrgQuotas},
	}
}

// query runs sqlText (with one %s for the key filter on col) per key chunk
// and turns each result row into a shape Row with scan.
func query(ctx context.Context, q store.Q, keys []string, col, sqlText string, lead []any,
	scan func(*sql.Rows) (Row, error)) ([]Row, error) {
	return loadKeys(keys, func(filter string, args []any) ([]Row, error) {
		rows, err := q.QueryContext(ctx, fmt.Sprintf(sqlText, filter), append(append([]any{}, lead...), args...)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Row
		for rows.Next() {
			r, err := scan(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return out, rows.Err()
	}, col)
}

func nullInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

// rowUserID reads userId from a members change row.
func rowUserID(c Change) string {
	var r struct {
		UserID string `json:"userId"`
	}
	_ = json.Unmarshal(c.Row, &r)
	return r.UserID
}

func routeByOrg(c Change, _ Scope) (string, Relevance) { return c.OrgID, Own }

// my_orgs is keyed by org id. Membership changes about the caller are theirs
// to know (join, leave, role); org renames only refresh orgs already sent.
func routeMyOrgs(c Change, s Scope) (string, Relevance) {
	switch c.Table {
	case "members":
		if rowUserID(c) == s.UserID {
			return c.OrgID, Own
		}
		return "", Skip
	default:
		return c.RowID, Refresh
	}
}

func routeAdminUsers(c Change, _ Scope) (string, Relevance) {
	if c.Table == "members" {
		return rowUserID(c), Own // org count
	}
	return c.RowID, Own
}

func loadMembers(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "m.id", `SELECT m.id, m.org_id, m.user_id, m.role, m.created_at, u.email, u.name
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.org_id = ? AND %s ORDER BY m.created_at`,
		[]any{s.OrgID}, func(rows *sql.Rows) (Row, error) {
			var m store.Member
			err := rows.Scan(&m.ID, &m.OrgID, &m.UserID, &m.Role, &m.CreatedAt, &m.Email, &m.Name)
			return Row{m.ID, m}, err
		})
}

type invitationRow struct {
	store.Invitation
	URL string `json:"url"`
}

// Pending, unexpired invitations: accepting or revoking one sends a delete.
// Expiry has no write, so clients also filter on expiresAt.
func (env Env) loadInvitations(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "id", `SELECT id, org_id, email, role, status, inviter_id, created_at, expires_at
		FROM invitations WHERE org_id = ? AND status = 'pending' AND expires_at > ? AND %s ORDER BY created_at DESC`,
		[]any{s.OrgID, env.Now().UnixMilli()}, func(rows *sql.Rows) (Row, error) {
			var i invitationRow
			err := rows.Scan(&i.ID, &i.OrgID, &i.Email, &i.Role, &i.Status, &i.InviterID, &i.CreatedAt, &i.ExpiresAt)
			i.URL = env.BaseURL + "/invite/" + i.ID
			return Row{i.ID, i}, err
		})
}

// Unrevoked keys. last_used_at isn't logged (it churns), so it is as fresh
// as the last snapshot or other change of that key.
func loadAPIKeys(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "id", `SELECT id, org_id, user_id, name, prefix, created_at, last_used_at, revoked_at
		FROM api_keys WHERE org_id = ? AND revoked_at IS NULL AND %s ORDER BY created_at DESC`,
		[]any{s.OrgID}, func(rows *sql.Rows) (Row, error) {
			var k store.APIKey
			var used, revoked sql.NullInt64
			err := rows.Scan(&k.ID, &k.OrgID, &k.UserID, &k.Name, &k.Prefix, &k.CreatedAt, &used, &revoked)
			k.LastUsedAt, k.RevokedAt = nullInt(used), nullInt(revoked)
			return Row{k.ID, k}, err
		})
}

type quotaRow struct {
	OrgID     string          `json:"orgId"`
	Overrides quota.Overrides `json:"overrides"`
	Limits    quota.Limits    `json:"limits"`
	Defaults  *quota.Limits   `json:"defaults,omitempty"`
	UpdatedAt int64           `json:"updatedAt"`
}

const quotaCols = `org_id, storage_bytes, max_apps, fn_requests_per_day, cpu_ms_per_request, updated_at`

func (env Env) scanQuota(rows *sql.Rows) (quotaRow, error) {
	var r quotaRow
	var sb, ma, fr, cpu sql.NullInt64
	err := rows.Scan(&r.OrgID, &sb, &ma, &fr, &cpu, &r.UpdatedAt)
	r.Overrides = quota.Overrides{StorageBytes: nullInt(sb), MaxApps: nullInt(ma), FnRequestsPerDay: nullInt(fr), CPUMsPerRequest: nullInt(cpu)}
	r.Limits = quota.Effective(r.Overrides, env.QuotaDefaults)
	return r, err
}

// org_quotas: one row (key = org id) with the overrides and effective limits.
func (env Env) loadOrgQuotas(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "org_id", `SELECT `+quotaCols+` FROM org_quotas WHERE org_id = ? AND %s`,
		[]any{s.OrgID}, func(rows *sql.Rows) (Row, error) {
			r, err := env.scanQuota(rows)
			return Row{r.OrgID, r}, err
		})
}

// admin_org_quotas: every org's quota row, plus the platform defaults the
// quota editor shows as placeholders.
func (env Env) loadAdminOrgQuotas(ctx context.Context, q store.Q, _ Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "org_id", `SELECT `+quotaCols+` FROM org_quotas WHERE %s`,
		nil, func(rows *sql.Rows) (Row, error) {
			r, err := env.scanQuota(rows)
			d := env.QuotaDefaults
			r.Defaults = &d
			return Row{r.OrgID, r}, err
		})
}

type usageRow struct {
	OrgID string `json:"orgId"`
	quota.Usage
	UpdatedAt int64 `json:"updatedAt"`
}

func loadUsage(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "org_id", `SELECT org_id, storage_bytes, apps, fn_requests_today, updated_at
		FROM org_usage WHERE org_id = ? AND %s`,
		[]any{s.OrgID}, func(rows *sql.Rows) (Row, error) {
			var u usageRow
			err := rows.Scan(&u.OrgID, &u.StorageBytes, &u.Apps, &u.FnRequestsDay, &u.UpdatedAt)
			return Row{u.OrgID, u}, err
		})
}

func loadMyOrgs(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "o.id", `SELECT o.id, o.slug, o.name, o.default_file_ttl, o.created_at, o.updated_at, m.role
		FROM members m JOIN orgs o ON o.id = m.org_id WHERE m.user_id = ? AND %s ORDER BY o.name`,
		[]any{s.UserID}, func(rows *sql.Rows) (Row, error) {
			var m store.Membership
			err := rows.Scan(&m.ID, &m.Slug, &m.Name, &m.DefaultFileTTL, &m.CreatedAt, &m.UpdatedAt, &m.Role)
			return Row{m.ID, m}, err
		})
}

type adminUserRow struct {
	ID            string  `json:"id"`
	Email         string  `json:"email"`
	Name          string  `json:"name"`
	PlatformAdmin bool    `json:"platformAdmin"`
	AdminViaEnv   bool    `json:"adminViaEnv"`
	BannedAt      *int64  `json:"bannedAt"`
	BanReason     *string `json:"banReason"`
	CreatedAt     int64   `json:"createdAt"`
	Orgs          int64   `json:"orgs"`
}

func (env Env) loadAdminUsers(ctx context.Context, q store.Q, _ Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "u.id", `SELECT u.id, u.email, u.name, u.platform_admin, u.banned_at, u.ban_reason, u.created_at,
		(SELECT count(*) FROM members m WHERE m.user_id = u.id)
		FROM users u WHERE %s ORDER BY u.created_at`,
		nil, func(rows *sql.Rows) (Row, error) {
			var u adminUserRow
			var banned sql.NullInt64
			var reason sql.NullString
			err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PlatformAdmin, &banned, &reason, &u.CreatedAt, &u.Orgs)
			u.BannedAt = nullInt(banned)
			if reason.Valid {
				u.BanReason = &reason.String
			}
			u.AdminViaEnv = env.IsAdminEmail(u.Email)
			u.PlatformAdmin = u.PlatformAdmin || u.AdminViaEnv
			return Row{u.ID, u}, err
		})
}

type adminOrgRow struct {
	store.Org
	Members int64       `json:"members"`
	Usage   quota.Usage `json:"usage"`
}

func loadAdminOrgs(ctx context.Context, q store.Q, _ Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "o.id", `SELECT o.id, o.slug, o.name, o.default_file_ttl, o.created_at, o.updated_at,
		(SELECT count(*) FROM members m WHERE m.org_id = o.id),
		COALESCE(u.storage_bytes, 0), COALESCE(u.apps, 0), COALESCE(u.fn_requests_today, 0)
		FROM orgs o LEFT JOIN org_usage u ON u.org_id = o.id WHERE %s ORDER BY o.created_at`,
		nil, func(rows *sql.Rows) (Row, error) {
			var o adminOrgRow
			err := rows.Scan(&o.ID, &o.Slug, &o.Name, &o.DefaultFileTTL, &o.CreatedAt, &o.UpdatedAt, &o.Members,
				&o.Usage.StorageBytes, &o.Usage.Apps, &o.Usage.FnRequestsDay)
			return Row{o.ID, o}, err
		})
}
