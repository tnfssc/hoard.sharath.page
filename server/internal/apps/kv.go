package apps

import (
	"context"
	"database/sql"
	"errors"

	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

// KV limits per app (same as the legacy prototype and the hoard-app skill).
const (
	KVMaxKeyBytes   = 128
	KVMaxValueBytes = 1 << 20
	KVMaxKeys       = 10000
	KVMaxList       = 1000
)

var (
	ErrKVKey     = &UserError{Code: "kv_key", Msg: "KV key must be 1 to 128 bytes"}
	ErrKVValue   = &UserError{Code: "kv_value", Msg: "KV value must be at most 1 MiB"}
	ErrKVTooMany = &UserError{Code: "kv_keys", Msg: "KV holds at most 10000 keys per app"}
)

// KVGet returns the value, or ok=false.
func (s *Service) KVGet(ctx context.Context, appID, key string) ([]byte, bool, error) {
	if len(key) == 0 || len(key) > KVMaxKeyBytes {
		return nil, false, ErrKVKey
	}
	var v []byte
	err := s.st.DB().QueryRowContext(ctx, `SELECT value FROM kv WHERE app_id = ? AND key = ?`, appID, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return v, err == nil, err
}

// KVPut stores a value, charging key+value bytes to the org's storage quota.
func (s *Service) KVPut(ctx context.Context, orgID, appID, key string, value []byte) error {
	if len(key) == 0 || len(key) > KVMaxKeyBytes {
		return ErrKVKey
	}
	if len(value) > KVMaxValueBytes {
		return ErrKVValue
	}
	now := s.now().UnixMilli()
	_, err := s.st.Write(ctx, func(tx store.Tx) error {
		var old sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT length(CAST(value AS BLOB)) FROM kv WHERE app_id = ? AND key = ?`, appID, key).Scan(&old); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		newBytes := int64(len(key) + len(value))
		delta := newBytes
		if old.Valid {
			delta -= int64(len(key)) + old.Int64
		} else {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM kv WHERE app_id = ?`, appID).Scan(&n); err != nil {
				return err
			}
			if n >= KVMaxKeys {
				return ErrKVTooMany
			}
		}
		if delta > 0 {
			limits, usage, err := s.Limits(ctx, tx, orgID)
			if err != nil {
				return err
			}
			if err := quota.CheckAdd(usage, limits, quota.Storage, delta); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO kv (app_id, key, value, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (app_id, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			appID, key, value, now); err != nil {
			return err
		}
		return s.addKVBytes(ctx, tx, orgID, appID, delta, now)
	})
	return err
}

// KVDelete removes a key; deleting a missing key is not an error.
func (s *Service) KVDelete(ctx context.Context, orgID, appID, key string) error {
	if len(key) == 0 || len(key) > KVMaxKeyBytes {
		return ErrKVKey
	}
	now := s.now().UnixMilli()
	_, err := s.st.Write(ctx, func(tx store.Tx) error {
		var old sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT length(CAST(value AS BLOB)) FROM kv WHERE app_id = ? AND key = ?`, appID, key).Scan(&old); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE app_id = ? AND key = ?`, appID, key); err != nil {
			return err
		}
		return s.addKVBytes(ctx, tx, orgID, appID, -(int64(len(key)) + old.Int64), now)
	})
	return err
}

func (s *Service) addKVBytes(ctx context.Context, tx store.Tx, orgID, appID string, delta, now int64) error {
	if delta == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE apps SET kv_bytes = kv_bytes + ? WHERE id = ?`, delta, appID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE org_usage SET storage_bytes = storage_bytes + ?, updated_at = ? WHERE org_id = ?`, delta, now, orgID)
	return err
}

// KVList returns keys with the prefix in byte order, at most KVMaxList.
func (s *Service) KVList(ctx context.Context, appID, prefix string) ([]string, error) {
	rows, err := s.st.DB().QueryContext(ctx, `SELECT key FROM kv WHERE app_id = ? AND (? = '' OR instr(key, ?) = 1) ORDER BY key LIMIT ?`,
		appID, prefix, prefix, KVMaxList)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}
