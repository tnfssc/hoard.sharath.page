package store

import (
	"context"
)

// CreatePasswordReset stores a reset token by its hash. Earlier unused tokens
// for the user are dropped first (see DeleteOpenPasswordResets) by the caller.
func CreatePasswordReset(ctx context.Context, q Q, tokenHash, userID string, createdAt, expiresAt int64) error {
	return exec(ctx, q, `INSERT INTO password_resets (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		tokenHash, userID, createdAt, expiresAt)
}

// DeleteOpenPasswordResets drops a user's unused reset tokens, so only the
// newest link works.
func DeleteOpenPasswordResets(ctx context.Context, q Q, userID string) error {
	return exec(ctx, q, `DELETE FROM password_resets WHERE user_id = ? AND used_at IS NULL`, userID)
}

// ConsumePasswordReset marks an unexpired, unused token as used and returns
// its user. ErrNotFound covers unknown, used and expired tokens alike. Run it
// inside a Write so the read and the update cannot interleave with another.
func ConsumePasswordReset(ctx context.Context, q Q, tokenHash string, now int64) (string, error) {
	var userID string
	err := q.QueryRowContext(ctx, `SELECT user_id FROM password_resets
		WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`, tokenHash, now).Scan(&userID)
	if err != nil {
		return "", mapErr(err)
	}
	if err := execOne(ctx, q, `UPDATE password_resets SET used_at = ? WHERE token_hash = ? AND used_at IS NULL`,
		now, tokenHash); err != nil {
		return "", err
	}
	return userID, nil
}

// DeleteExpiredPasswordResets is run by the janitor.
func DeleteExpiredPasswordResets(ctx context.Context, q Q, now int64) error {
	return exec(ctx, q, `DELETE FROM password_resets WHERE expires_at <= ?`, now)
}

// SetPasswordHash replaces a user's password hash. Not a change-log column.
func SetPasswordHash(ctx context.Context, q Q, userID, hash string, now int64) error {
	return execOne(ctx, q, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, now, userID)
}
