package store

import (
	"context"
	"database/sql"
)

type Session struct {
	ID          string
	UserID      string
	ActiveOrgID string
	CreatedAt   int64
	ExpiresAt   int64
	LastSeenAt  int64
}

func CreateSession(ctx context.Context, q Q, s *Session, ip, userAgent string) error {
	return exec(ctx, q, `INSERT INTO sessions (id, user_id, active_org_id, created_at, expires_at, last_seen_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.UserID, nullStr(s.ActiveOrgID), s.CreatedAt, s.ExpiresAt, s.LastSeenAt, ip, truncate(userAgent, 512))
}

// SessionByID returns an unexpired session.
func SessionByID(ctx context.Context, q Q, id string, now int64) (*Session, error) {
	var s Session
	var org sql.NullString
	err := q.QueryRowContext(ctx, `SELECT id, user_id, active_org_id, created_at, expires_at, last_seen_at
		FROM sessions WHERE id = ? AND expires_at > ?`, id, now).
		Scan(&s.ID, &s.UserID, &org, &s.CreatedAt, &s.ExpiresAt, &s.LastSeenAt)
	if err != nil {
		return nil, mapErr(err)
	}
	s.ActiveOrgID = org.String
	return &s, nil
}

func ExtendSession(ctx context.Context, q Q, id string, expiresAt, now int64) error {
	return exec(ctx, q, `UPDATE sessions SET expires_at = ?, last_seen_at = ? WHERE id = ?`, expiresAt, now, id)
}

func SetActiveOrg(ctx context.Context, q Q, sessionID, orgID string) error {
	return execOne(ctx, q, `UPDATE sessions SET active_org_id = ? WHERE id = ?`, nullStr(orgID), sessionID)
}

func DeleteSession(ctx context.Context, q Q, id string) error {
	return exec(ctx, q, `DELETE FROM sessions WHERE id = ?`, id)
}

// DeleteUserSessions signs a user out everywhere (password reset).
func DeleteUserSessions(ctx context.Context, q Q, userID string) error {
	return exec(ctx, q, `DELETE FROM sessions WHERE user_id = ?`, userID)
}

// DeleteExpiredSessions is run by the janitor.
func DeleteExpiredSessions(ctx context.Context, q Q, now int64) error {
	return exec(ctx, q, `DELETE FROM sessions WHERE expires_at <= ?`, now)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
