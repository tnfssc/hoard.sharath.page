package store

import (
	"context"
	"database/sql"
)

// APIKey JSON matches `api_keys` change-log rows; the hash never leaves here.
type APIKey struct {
	ID         string `json:"id"`
	OrgID      string `json:"orgId"`
	UserID     string `json:"userId"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
	RevokedAt  *int64 `json:"revokedAt"`
}

const keyCols = `id, org_id, user_id, name, prefix, created_at, last_used_at, revoked_at`

func scanKey(row interface{ Scan(...any) error }) (*APIKey, error) {
	var k APIKey
	var used, revoked sql.NullInt64
	if err := row.Scan(&k.ID, &k.OrgID, &k.UserID, &k.Name, &k.Prefix, &k.CreatedAt, &used, &revoked); err != nil {
		return nil, mapErr(err)
	}
	k.LastUsedAt, k.RevokedAt = nullInt(used), nullInt(revoked)
	return &k, nil
}

func CreateAPIKey(ctx context.Context, q Q, k *APIKey, hash string) error {
	return exec(ctx, q, `INSERT INTO api_keys (id, org_id, user_id, name, prefix, key_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.OrgID, k.UserID, k.Name, k.Prefix, hash, k.CreatedAt)
}

// ActiveAPIKeyByHash returns an unrevoked key.
func ActiveAPIKeyByHash(ctx context.Context, q Q, hash string) (*APIKey, error) {
	return scanKey(q.QueryRowContext(ctx, `SELECT `+keyCols+` FROM api_keys WHERE key_hash = ? AND revoked_at IS NULL`, hash))
}

// ListAPIKeys returns the org's unrevoked keys.
func ListAPIKeys(ctx context.Context, q Q, orgID string) ([]APIKey, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+keyCols+` FROM api_keys WHERE org_id = ? AND revoked_at IS NULL ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func RevokeAPIKey(ctx context.Context, q Q, orgID, id string, now int64) error {
	return execOne(ctx, q, `UPDATE api_keys SET revoked_at = ? WHERE id = ? AND org_id = ? AND revoked_at IS NULL`, now, id, orgID)
}

func TouchAPIKey(ctx context.Context, q Q, id string, now int64) error {
	return exec(ctx, q, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now, id)
}
