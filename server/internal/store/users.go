package store

import (
	"context"
	"database/sql"
	"strings"
)

type User struct {
	ID            string  `json:"id"`
	Email         string  `json:"email"`
	Name          string  `json:"name"`
	PlatformAdmin bool    `json:"platformAdmin"`
	BannedAt      *int64  `json:"bannedAt"`
	BanReason     *string `json:"banReason"`
	CreatedAt     int64   `json:"createdAt"`
	PasswordHash  string  `json:"-"`
}

const userCols = `id, email, name, platform_admin, banned_at, ban_reason, created_at, password_hash`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var banned sql.NullInt64
	var reason sql.NullString
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PlatformAdmin, &banned, &reason, &u.CreatedAt, &u.PasswordHash); err != nil {
		return nil, mapErr(err)
	}
	u.BannedAt = nullInt(banned)
	if reason.Valid {
		u.BanReason = &reason.String
	}
	return &u, nil
}

// NormalizeEmail is the stored form of an email address.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func CountUsers(ctx context.Context, q Q) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

func CreateUser(ctx context.Context, q Q, u *User, now int64) error {
	u.CreatedAt = now
	return exec(ctx, q, `INSERT INTO users (id, email, name, password_hash, platform_admin, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, u.ID, u.Email, u.Name, u.PasswordHash, u.PlatformAdmin, now, now)
}

func UserByEmail(ctx context.Context, q Q, email string) (*User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, NormalizeEmail(email)))
}

func UserByID(ctx context.Context, q Q, id string) (*User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// AdminUser is a row of the platform admin users list.
type AdminUser struct {
	User
	Orgs int64 `json:"orgs"`
}

func ListUsers(ctx context.Context, q Q) ([]AdminUser, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+userCols+`,
		(SELECT count(*) FROM members m WHERE m.user_id = users.id)
		FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUser{}
	for rows.Next() {
		var u User
		var banned sql.NullInt64
		var reason sql.NullString
		var orgs int64
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PlatformAdmin, &banned, &reason, &u.CreatedAt, &u.PasswordHash, &orgs); err != nil {
			return nil, err
		}
		u.BannedAt = nullInt(banned)
		if reason.Valid {
			u.BanReason = &reason.String
		}
		out = append(out, AdminUser{User: u, Orgs: orgs})
	}
	return out, rows.Err()
}

// SetBanned bans or unbans a user. Banning revokes every session; API keys
// stop working because the principal check refuses banned users.
func SetBanned(ctx context.Context, q Q, id string, banned bool, reason string, now int64) error {
	if banned {
		if err := execOne(ctx, q, `UPDATE users SET banned_at = ?, ban_reason = ?, updated_at = ? WHERE id = ?`,
			now, nullStr(reason), now, id); err != nil {
			return err
		}
		return exec(ctx, q, `DELETE FROM sessions WHERE user_id = ?`, id)
	}
	return execOne(ctx, q, `UPDATE users SET banned_at = NULL, ban_reason = NULL, updated_at = ? WHERE id = ?`, now, id)
}

func SetPlatformAdmin(ctx context.Context, q Q, id string, admin bool, now int64) error {
	return execOne(ctx, q, `UPDATE users SET platform_admin = ?, updated_at = ? WHERE id = ?`, admin, now, id)
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
