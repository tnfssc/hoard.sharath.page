package livesync

import (
	"context"
	"database/sql"

	"hoard.sharath.page/server/internal/store"
)

type fileRow struct {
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

// FileShapes returns the live sync shape for standalone per-org files.
func FileShapes(env Env) []Shape {
	return []Shape{
		{Name: "files", Kind: KindOrg, Tables: []string{"files"}, Load: env.loadFiles},
	}
}

func (env Env) loadFiles(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
	return query(ctx, q, keys, "f.id", `SELECT f.id, f.org_id, f.uploaded_by, COALESCE(u.name, ''), COALESCE(u.email, ''),
		f.filename, f.content_type, f.size, f.sha256, f.expires_at, f.created_at, f.updated_at
		FROM files f LEFT JOIN users u ON u.id = f.uploaded_by
		WHERE f.org_id = ? AND (f.expires_at IS NULL OR f.expires_at > ?) AND %s
		ORDER BY f.created_at DESC, f.id DESC`,
		[]any{s.OrgID, env.Now().UnixMilli()}, func(rows *sql.Rows) (Row, error) {
			var f fileRow
			var exp sql.NullInt64
			err := rows.Scan(&f.ID, &f.OrgID, &f.UploadedBy, &f.UploaderName, &f.UploaderEmail,
				&f.Filename, &f.ContentType, &f.Size, &f.SHA256, &exp, &f.CreatedAt, &f.UpdatedAt)
			if err != nil {
				return Row{}, err
			}
			f.ExpiresAt = nullInt(exp)
			if env.FileURL != nil {
				f.URL = env.FileURL(f.ID, f.Filename)
			}
			return Row{f.ID, f}, nil
		})
}
