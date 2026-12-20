package store

import (
	"context"
	"database/sql"
)

// Org JSON matches the `orgs` rows in the change log.
type Org struct {
	ID             string `json:"id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	DefaultFileTTL string `json:"defaultFileTtl"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

// Membership is an org as seen by one of its members.
type Membership struct {
	Org
	Role string `json:"role"`
}

// Member JSON matches `members` change-log rows plus user display fields.
type Member struct {
	ID        string `json:"id"`
	OrgID     string `json:"orgId"`
	UserID    string `json:"userId"`
	Role      string `json:"role"`
	CreatedAt int64  `json:"createdAt"`
	Email     string `json:"email"`
	Name      string `json:"name"`
}

// CreateOrg inserts the org, makes creator its admin and seeds quota and
// usage rows (quota columns NULL = platform defaults).
func CreateOrg(ctx context.Context, q Q, o *Org, creatorID, memberID string, now int64) error {
	o.CreatedAt, o.UpdatedAt = now, now
	if err := exec(ctx, q, `INSERT INTO orgs (id, slug, name, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		o.ID, o.Slug, o.Name, creatorID, now, now); err != nil {
		return err
	}
	if err := AddMember(ctx, q, memberID, o.ID, creatorID, "admin", now); err != nil {
		return err
	}
	if err := exec(ctx, q, `INSERT INTO org_quotas (org_id, updated_at) VALUES (?, ?)`, o.ID, now); err != nil {
		return err
	}
	return exec(ctx, q, `INSERT INTO org_usage (org_id, updated_at) VALUES (?, ?)`, o.ID, now)
}

func OrgByID(ctx context.Context, q Q, id string) (*Org, error) {
	var o Org
	err := q.QueryRowContext(ctx, `SELECT id, slug, name, default_file_ttl, created_at, updated_at FROM orgs WHERE id = ?`, id).
		Scan(&o.ID, &o.Slug, &o.Name, &o.DefaultFileTTL, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &o, nil
}

func RenameOrg(ctx context.Context, q Q, id, name string, now int64) error {
	return execOne(ctx, q, `UPDATE orgs SET name = ?, updated_at = ? WHERE id = ?`, name, now, id)
}

func SetOrgDefaultFileTTL(ctx context.Context, q Q, id, ttl string, now int64) error {
	return execOne(ctx, q, `UPDATE orgs SET default_file_ttl = ?, updated_at = ? WHERE id = ?`, ttl, now, id)
}

func OrgsForUser(ctx context.Context, q Q, userID string) ([]Membership, error) {
	rows, err := q.QueryContext(ctx, `SELECT o.id, o.slug, o.name, o.default_file_ttl, o.created_at, o.updated_at, m.role
		FROM members m JOIN orgs o ON o.id = m.org_id WHERE m.user_id = ? ORDER BY o.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.ID, &m.Slug, &m.Name, &m.DefaultFileTTL, &m.CreatedAt, &m.UpdatedAt, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MemberRole returns the user's role in org, or ErrNotFound.
func MemberRole(ctx context.Context, q Q, orgID, userID string) (string, error) {
	var role string
	err := q.QueryRowContext(ctx, `SELECT role FROM members WHERE org_id = ? AND user_id = ?`, orgID, userID).Scan(&role)
	return role, mapErr(err)
}

func AddMember(ctx context.Context, q Q, id, orgID, userID, role string, now int64) error {
	return exec(ctx, q, `INSERT INTO members (id, org_id, user_id, role, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, orgID, userID, role, now)
}

func ListMembers(ctx context.Context, q Q, orgID string) ([]Member, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.org_id, m.user_id, m.role, m.created_at, u.email, u.name
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.org_id = ? ORDER BY m.created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.ID, &m.OrgID, &m.UserID, &m.Role, &m.CreatedAt, &m.Email, &m.Name); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func CountAdmins(ctx context.Context, q Q, orgID string) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM members WHERE org_id = ? AND role = 'admin'`, orgID).Scan(&n)
	return n, err
}

func SetMemberRole(ctx context.Context, q Q, orgID, userID, role string) error {
	return execOne(ctx, q, `UPDATE members SET role = ? WHERE org_id = ? AND user_id = ?`, role, orgID, userID)
}

// RemoveMember deletes the membership and clears the org from the user's
// sessions so a removed member loses the tenant immediately.
func RemoveMember(ctx context.Context, q Q, orgID, userID string) error {
	if err := execOne(ctx, q, `DELETE FROM members WHERE org_id = ? AND user_id = ?`, orgID, userID); err != nil {
		return err
	}
	return exec(ctx, q, `UPDATE sessions SET active_org_id = NULL WHERE user_id = ? AND active_org_id = ?`, userID, orgID)
}

// AdminOrg is a row of the platform admin orgs list.
type AdminOrg struct {
	Org
	Members   int64     `json:"members"`
	Overrides Overrides `json:"overrides"`
	Usage     Usage     `json:"usage"`
}

func ListOrgs(ctx context.Context, q Q) ([]AdminOrg, error) {
	rows, err := q.QueryContext(ctx, `SELECT o.id, o.slug, o.name, o.default_file_ttl, o.created_at, o.updated_at,
		(SELECT count(*) FROM members m WHERE m.org_id = o.id),
		q.storage_bytes, q.max_apps, q.fn_requests_per_day, q.cpu_ms_per_request,
		COALESCE(u.storage_bytes, 0), COALESCE(u.apps, 0), COALESCE(u.fn_requests_today, 0)
		FROM orgs o LEFT JOIN org_quotas q ON q.org_id = o.id LEFT JOIN org_usage u ON u.org_id = o.id
		ORDER BY o.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminOrg{}
	for rows.Next() {
		var a AdminOrg
		var sb, ma, fr, cpu sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Slug, &a.Name, &a.DefaultFileTTL, &a.CreatedAt, &a.UpdatedAt, &a.Members,
			&sb, &ma, &fr, &cpu, &a.Usage.StorageBytes, &a.Usage.Apps, &a.Usage.FnRequestsDay); err != nil {
			return nil, err
		}
		a.Overrides = Overrides{StorageBytes: nullInt(sb), MaxApps: nullInt(ma), FnRequestsPerDay: nullInt(fr), CPUMsPerRequest: nullInt(cpu)}
		out = append(out, a)
	}
	return out, rows.Err()
}
