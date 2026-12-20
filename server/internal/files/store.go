package files

import (
	"context"
	"database/sql"
	"errors"

	"hoard.sharath.page/server/internal/store"
)

// File is one uploaded standalone file in an org.
type File struct {
	ID            string `json:"id"`
	OrgID         string `json:"orgId"`
	UploadedBy    string `json:"uploadedBy"`
	UploaderName  string `json:"uploaderName"`
	UploaderEmail string `json:"uploaderEmail"`
	Filename      string `json:"filename"`
	ContentType   string `json:"contentType"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	ExpiresAt     *int64 `json:"expiresAt"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
	URL           string `json:"url"`
}

const selectFiles = `SELECT f.id, f.org_id, f.uploaded_by, COALESCE(u.name, ''), COALESCE(u.email, ''),
	f.filename, f.content_type, f.size, f.sha256, f.expires_at, f.created_at, f.updated_at
	FROM files f LEFT JOIN users u ON u.id = f.uploaded_by `

func scanFile(row interface{ Scan(...any) error }) (*File, error) {
	var f File
	var exp sql.NullInt64
	if err := row.Scan(&f.ID, &f.OrgID, &f.UploadedBy, &f.UploaderName, &f.UploaderEmail,
		&f.Filename, &f.ContentType, &f.Size, &f.SHA256, &exp, &f.CreatedAt, &f.UpdatedAt); err != nil {
		return nil, err
	}
	if exp.Valid {
		v := exp.Int64
		f.ExpiresAt = &v
	}
	return &f, nil
}

func mapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func insertFile(ctx context.Context, q store.Q, f *File) error {
	_, err := q.ExecContext(ctx, `INSERT INTO files
		(id, org_id, uploaded_by, filename, content_type, size, sha256, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.OrgID, f.UploadedBy, f.Filename, f.ContentType, f.Size, f.SHA256, f.ExpiresAt, f.CreatedAt, f.UpdatedAt)
	return err
}

func fileByID(ctx context.Context, q store.Q, id string) (*File, error) {
	f, err := scanFile(q.QueryRowContext(ctx, selectFiles+`WHERE f.id = ?`, id))
	return f, mapNotFound(err)
}

func fileInOrg(ctx context.Context, q store.Q, orgID, id string) (*File, error) {
	f, err := scanFile(q.QueryRowContext(ctx, selectFiles+`WHERE f.id = ? AND f.org_id = ?`, id, orgID))
	return f, mapNotFound(err)
}

func listOrgFiles(ctx context.Context, q store.Q, orgID string, now int64) ([]*File, error) {
	rows, err := q.QueryContext(ctx, selectFiles+`WHERE f.org_id = ? AND (f.expires_at IS NULL OR f.expires_at > ?)
		ORDER BY f.created_at DESC, f.id DESC`, orgID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*File{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func updateFileRow(ctx context.Context, q store.Q, orgID, id, filename string, expiresAt *int64, now int64) error {
	res, err := q.ExecContext(ctx, `UPDATE files SET filename = ?, expires_at = ?, updated_at = ? WHERE id = ? AND org_id = ?`,
		filename, expiresAt, now, id, orgID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func deleteFileRow(ctx context.Context, q store.Q, orgID, id string) error {
	res, err := q.ExecContext(ctx, `DELETE FROM files WHERE id = ? AND org_id = ?`, id, orgID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

type expiredRow struct {
	ID    string
	OrgID string
}

func listExpiredFiles(ctx context.Context, q store.Q, now int64, limit int) ([]expiredRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, org_id FROM files WHERE expires_at IS NOT NULL AND expires_at <= ? LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []expiredRow
	for rows.Next() {
		var r expiredRow
		if err := rows.Scan(&r.ID, &r.OrgID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
