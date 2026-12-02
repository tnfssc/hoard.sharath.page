package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"hoard.sharath.page/server/internal/store"
)

// AppSession is a signed-in browser on one app host.
type AppSession struct {
	ID        string `json:"id"`
	AppID     string `json:"appId"`
	UserID    string `json:"-"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	// Filled for listings: the app's host (<label>.<org>.<APPS_DOMAIN>) and
	// name; empty when the app was deleted.
	AppHost string `json:"appHost,omitempty"`
	AppName string `json:"appName,omitempty"`

	appLabel, orgSlug string
}

func insertAppSession(ctx context.Context, q store.Q, s *AppSession, tokenHash string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO app_sessions (id, token_hash, user_id, app_id, created_at, expires_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, s.ID, tokenHash, s.UserID, s.AppID, s.CreatedAt, s.ExpiresAt, s.IP, s.UserAgent)
	return err
}

// appSessionByToken returns an unexpired session by cookie token hash.
func appSessionByToken(ctx context.Context, q store.Q, tokenHash string, now int64) (*AppSession, error) {
	var s AppSession
	err := q.QueryRowContext(ctx, `SELECT id, app_id, user_id, created_at, expires_at FROM app_sessions
		WHERE token_hash = ? AND expires_at > ?`, tokenHash, now).Scan(&s.ID, &s.AppID, &s.UserID, &s.CreatedAt, &s.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func listUserAppSessions(ctx context.Context, q store.Q, userID string, now int64) ([]AppSession, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.id, s.app_id, s.created_at, s.expires_at, s.ip, s.user_agent,
			COALESCE(a.label, ''), COALESCE(a.name, ''), COALESCE(o.slug, '')
		FROM app_sessions s LEFT JOIN apps a ON a.id = s.app_id LEFT JOIN orgs o ON o.id = a.org_id
		WHERE s.user_id = ? AND s.expires_at > ? ORDER BY s.created_at DESC`, userID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppSession{}
	for rows.Next() {
		var s AppSession
		if err := rows.Scan(&s.ID, &s.AppID, &s.CreatedAt, &s.ExpiresAt, &s.IP, &s.UserAgent, &s.appLabel, &s.AppName, &s.orgSlug); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func deleteAppSessionByToken(ctx context.Context, q store.Q, tokenHash string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM app_sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// deleteUserAppSession revokes one of the user's sessions.
func deleteUserAppSession(ctx context.Context, q store.Q, userID, id string) error {
	res, err := q.ExecContext(ctx, `DELETE FROM app_sessions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// RevokeUser deletes every app session of a user. Run it inside the write that
// signs the user out of the control plane or bans them.
func RevokeUser(ctx context.Context, q store.Q, userID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM app_sessions WHERE user_id = ?`, userID)
	return err
}

func deleteExpiredAppSessions(ctx context.Context, q store.Q, now int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM app_sessions WHERE expires_at <= ?`, now)
	return err
}

// OrgDefaultPolicy is the policy new apps of orgID start with.
func OrgDefaultPolicy(ctx context.Context, q store.Q, orgID string) (json.RawMessage, error) {
	var p string
	err := q.QueryRowContext(ctx, `SELECT policy FROM org_access_policies WHERE org_id = ?`, orgID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicPolicy, nil
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(p), nil
}

func setOrgDefaultPolicy(ctx context.Context, q store.Q, orgID string, policy json.RawMessage, userID string, now int64) error {
	_, err := q.ExecContext(ctx, `INSERT INTO org_access_policies (org_id, policy, updated_at, updated_by) VALUES (?, ?, ?, ?)
		ON CONFLICT (org_id) DO UPDATE SET policy = excluded.policy, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		orgID, string(policy), now, userID)
	return err
}
