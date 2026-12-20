package store

import (
	"context"
	"database/sql"

	"hoard.sharath.page/server/internal/quota"
)

type (
	Overrides = quota.Overrides
	Usage     = quota.Usage
)

func GetOverrides(ctx context.Context, q Q, orgID string) (Overrides, error) {
	var sb, ma, fr, cpu sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT storage_bytes, max_apps, fn_requests_per_day, cpu_ms_per_request
		FROM org_quotas WHERE org_id = ?`, orgID).Scan(&sb, &ma, &fr, &cpu)
	if err == sql.ErrNoRows {
		return Overrides{}, nil
	}
	if err != nil {
		return Overrides{}, err
	}
	return Overrides{StorageBytes: nullInt(sb), MaxApps: nullInt(ma), FnRequestsPerDay: nullInt(fr), CPUMsPerRequest: nullInt(cpu)}, nil
}

func SetOverrides(ctx context.Context, q Q, orgID string, o Overrides, by string, now int64) error {
	return exec(ctx, q, `INSERT INTO org_quotas (org_id, storage_bytes, max_apps, fn_requests_per_day, cpu_ms_per_request, updated_at, updated_by)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (org_id) DO UPDATE SET storage_bytes = excluded.storage_bytes, max_apps = excluded.max_apps,
		fn_requests_per_day = excluded.fn_requests_per_day, cpu_ms_per_request = excluded.cpu_ms_per_request,
		updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		orgID, o.StorageBytes, o.MaxApps, o.FnRequestsPerDay, o.CPUMsPerRequest, now, by)
}

func GetUsage(ctx context.Context, q Q, orgID string) (Usage, error) {
	var u Usage
	err := q.QueryRowContext(ctx, `SELECT storage_bytes, apps, fn_requests_today FROM org_usage WHERE org_id = ?`, orgID).
		Scan(&u.StorageBytes, &u.Apps, &u.FnRequestsDay)
	if err == sql.ErrNoRows {
		return Usage{}, nil
	}
	return u, err
}

// RecomputeOrgUsage refreshes org_usage.storage_bytes (active app deployments +
// KV bytes + unexpired standalone files) and org_usage.apps from the source tables.
func RecomputeOrgUsage(ctx context.Context, q Q, orgID string, now int64) error {
	return exec(ctx, q, `UPDATE org_usage SET
		storage_bytes = (SELECT COALESCE(SUM(d.size), 0) FROM apps a JOIN deployments d ON d.id = a.active_deployment_id WHERE a.org_id = ?)
			+ (SELECT COALESCE(SUM(kv_bytes), 0) FROM apps WHERE org_id = ?)
			+ (SELECT COALESCE(SUM(size), 0) FROM files WHERE org_id = ? AND (expires_at IS NULL OR expires_at > ?)),
		apps = (SELECT count(*) FROM apps WHERE org_id = ?),
		updated_at = ?
		WHERE org_id = ?`, orgID, orgID, orgID, now, orgID, now, orgID)
}

// Stats is the platform admin overview.
type Stats struct {
	Users          int64 `json:"users"`
	BannedUsers    int64 `json:"bannedUsers"`
	PlatformAdmins int64 `json:"platformAdmins"`
	Orgs           int64 `json:"orgs"`
	ActiveSessions int64 `json:"activeSessions"`
	ActiveAPIKeys  int64 `json:"activeApiKeys"`
	PendingInvites int64 `json:"pendingInvitations"`
	StorageBytes   int64 `json:"storageBytes"`
	Apps           int64 `json:"apps"`
	Files          int64 `json:"files"`
}

func GetStats(ctx context.Context, q Q, now int64) (Stats, error) {
	var s Stats
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM users),
		(SELECT count(*) FROM users WHERE banned_at IS NOT NULL),
		(SELECT count(*) FROM users WHERE platform_admin = 1),
		(SELECT count(*) FROM orgs),
		(SELECT count(*) FROM sessions WHERE expires_at > ?),
		(SELECT count(*) FROM api_keys WHERE revoked_at IS NULL),
		(SELECT count(*) FROM invitations WHERE status = 'pending' AND expires_at > ?),
		(SELECT COALESCE(SUM(storage_bytes), 0) FROM org_usage),
		(SELECT COALESCE(SUM(apps), 0) FROM org_usage),
		(SELECT count(*) FROM files WHERE expires_at IS NULL OR expires_at > ?)`, now, now, now).
		Scan(&s.Users, &s.BannedUsers, &s.PlatformAdmins, &s.Orgs, &s.ActiveSessions, &s.ActiveAPIKeys,
			&s.PendingInvites, &s.StorageBytes, &s.Apps, &s.Files)
	return s, err
}
