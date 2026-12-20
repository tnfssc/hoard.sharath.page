package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	idAlphabet       = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	uploadSessionTTL = 2 * time.Hour
	maxChunkCount    = 10_000
	maxThumbBytes    = 256 << 10
)

type File struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ExpiresAt   *int64 `json:"expiresAt"`
	CreatedAt   int64  `json:"createdAt"`
	URL         string `json:"url"`
	ThumbURL    string `json:"thumbUrl,omitempty"`
}

type uploadSession struct {
	UploadID     string `json:"uploadId"`
	UserID       string `json:"userId"`
	Filename     string `json:"filename"`
	ContentType  string `json:"contentType"`
	TTLSpec      string `json:"ttlSpec"`
	DeclaredSize int64  `json:"declaredSize"`
	ChunkSize    int64  `json:"chunkSize"`
	ExpiresAt    int64  `json:"expiresAt"`
}

func randomFileID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(b)
}

func validID(id string) bool {
	if len(id) < 4 || len(id) > 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func CleanFilename(raw string) string {
	s := path.Base(strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/")))
	if s == "." || s == ".." || s == "/" || s == "" {
		return "file"
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	clean := strings.TrimSpace(strings.TrimLeft(b.String(), "."))
	if clean == "" {
		return "file"
	}
	if runes := []rune(clean); len(runes) > 180 {
		if ext := []rune(path.Ext(clean)); len(ext) > 0 && len(ext) <= 24 {
			return string(runes[:180-len(ext)]) + string(ext)
		}
		return string(runes[:180])
	}
	return clean
}

var knownContentTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".heic": "image/heic", ".svg": "image/svg+xml",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
	".pdf": "application/pdf", ".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".json": "application/json", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".zip": "application/zip", ".gz": "application/gzip",
}

func detectContentType(filename, declared string, head []byte) string {
	ext := strings.ToLower(path.Ext(filename))
	if ct, ok := knownContentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	if len(head) > 0 {
		if d := http.DetectContentType(head); d != "application/octet-stream" {
			return d
		}
	}
	if mt, _, err := mime.ParseMediaType(strings.TrimSpace(declared)); err == nil && mt != "" && mt != "application/octet-stream" {
		return mt
	}
	return "application/octet-stream"
}

func (s *Server) blobPath(id string) string  { return filepath.Join(s.filesRoot, "blobs", id) }
func (s *Server) thumbPath(id string) string { return filepath.Join(s.filesRoot, "thumbs", id) }
func (s *Server) tmpDir() string             { return filepath.Join(s.filesRoot, "tmp") }
func (s *Server) uploadDir(id string) string { return filepath.Join(s.filesRoot, "uploads", id) }

func (s *Server) thumbURL(id string) string {
	if _, err := os.Stat(s.thumbPath(id)); err == nil {
		return APIPrefix + "/thumbs/" + id
	}
	return ""
}

func (s *Server) validateTTL(raw string) (time.Duration, string, error) {
	dur, never, err := ParseTTL(raw)
	if err != nil {
		return 0, "", errBad("invalid_ttl", "Expiry must be a duration like 1h, 24h, 3d, 7d, 30d, or never.")
	}
	if never {
		if !s.cfg.AllowNeverExpire {
			return 0, "", errBad("invalid_ttl", "Files on this server must have an expiry.")
		}
		return 0, "never", nil
	}
	if dur < time.Minute {
		return 0, "", errBad("invalid_ttl", "Expiry must be at least 1 minute.")
	}
	if s.cfg.MaxTTL > 0 && dur > s.cfg.MaxTTL {
		return 0, "", errBad("invalid_ttl", fmt.Sprintf("Expiry exceeds server maximum of %s.", FormatTTL(s.cfg.MaxTTL)))
	}
	return dur, FormatTTL(dur), nil
}

func (s *Server) resolveExpiry(userDefault, requestedTTL string, now time.Time) (*int64, error) {
	if strings.TrimSpace(requestedTTL) != "" {
		dur, _, err := s.validateTTL(requestedTTL)
		if err != nil || dur == 0 {
			return nil, err
		}
		exp := now.Add(dur).UnixMilli()
		return &exp, nil
	}
	if strings.TrimSpace(userDefault) != "" {
		if dur, never, err := ParseTTL(userDefault); err == nil {
			if never && s.cfg.AllowNeverExpire {
				return nil, nil
			}
			if !never {
				if s.cfg.MaxTTL > 0 && dur > s.cfg.MaxTTL {
					dur = s.cfg.MaxTTL
				}
				exp := now.Add(dur).UnixMilli()
				return &exp, nil
			}
		}
	}
	if s.cfg.DefaultTTL <= 0 {
		return nil, nil
	}
	exp := now.Add(s.cfg.DefaultTTL).UnixMilli()
	return &exp, nil
}

func (s *Server) storageUsed(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID string, nowMs int64) (int64, error) {
	var used int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM files WHERE user_id = ? AND (expires_at IS NULL OR expires_at > ?)`, userID, nowMs).Scan(&used)
	return used, err
}

func (s *Server) checkStorage(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID string, adding, nowMs int64) error {
	if s.cfg.MaxStorageBytes <= 0 {
		return nil
	}
	used, err := s.storageUsed(ctx, q, userID, nowMs)
	if err != nil {
		return err
	}
	if used+adding > s.cfg.MaxStorageBytes || used+adding < used {
		return &apiError{http.StatusForbidden, "quota_exceeded", "Storage limit reached. Delete old files to upload more."}
	}
	return nil
}

type headCapture struct{ buf bytes.Buffer }

func (h *headCapture) Write(p []byte) (int, error) {
	if rem := 512 - h.buf.Len(); rem > 0 {
		h.buf.Write(p[:min(len(p), rem)])
	}
	return len(p), nil
}

func (s *Server) spoolReader(r io.Reader, maxBytes int64) (tmpPath string, size int64, sum string, head []byte, err error) {
	tmp, err := os.CreateTemp(s.tmpDir(), "blob-*")
	if err != nil {
		return "", 0, "", nil, err
	}
	tmpPath = tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	hasher := sha256.New()
	var hc headCapture
	n, err := io.Copy(io.MultiWriter(tmp, hasher, &hc), io.LimitReader(r, maxBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return "", 0, "", nil, errTooLarge
		}
		return "", 0, "", nil, err
	}
	if n > maxBytes {
		return "", 0, "", nil, errTooLarge
	}
	cleanup = false
	return tmpPath, n, hex.EncodeToString(hasher.Sum(nil)), hc.buf.Bytes(), nil
}

func (s *Server) commitStaged(ctx context.Context, userID, filename, contentType string, size int64, sum string, expiresAt *int64, stagedPath string, now time.Time) (*File, error) {
	id := randomFileID()
	dst := s.blobPath(id)
	if err := os.Rename(stagedPath, dst); err != nil {
		_ = os.Remove(stagedPath)
		return nil, err
	}
	nowMs := now.UnixMilli()
	f := &File{
		ID: id, Filename: filename, ContentType: contentType, Size: size, SHA256: sum,
		ExpiresAt: expiresAt, CreatedAt: nowMs, URL: s.cfg.FileURL(id, filename),
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if err := s.checkStorage(ctx, tx, userID, size, nowMs); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO files (id, user_id, filename, content_type, size, sha256, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			f.ID, userID, f.Filename, f.ContentType, f.Size, f.SHA256, f.ExpiresAt, f.CreatedAt)
		return err
	})
	if err != nil {
		_ = os.Remove(dst)
		return nil, err
	}
	return f, nil
}

func (s *Server) loadUploadSession(userID, uploadID string) (*uploadSession, string, error) {
	if !strings.HasPrefix(uploadID, "upl_") || !validID(uploadID) {
		return nil, "", ErrNotFound
	}
	dir := s.uploadDir(uploadID)
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	var sess uploadSession
	if json.Unmarshal(data, &sess) != nil || sess.UserID != userID {
		return nil, "", ErrNotFound
	}
	if sess.ExpiresAt <= s.now().UnixMilli() {
		_ = os.RemoveAll(dir)
		return nil, "", ErrNotFound
	}
	return &sess, dir, nil
}

func (s *Server) Sweep(ctx context.Context) int {
	now := s.now()
	nowMs := now.UnixMilli()
	removed := 0
	for {
		rows, err := s.db.sql.QueryContext(ctx, `SELECT id FROM files WHERE expires_at IS NOT NULL AND expires_at <= ? LIMIT 200`, nowMs)
		if err != nil {
			slog.Warn("sweep query", "err", err)
			break
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		if len(ids) == 0 {
			break
		}
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			for _, id := range ids {
				if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			slog.Warn("sweep delete", "err", err)
			break
		}
		for _, id := range ids {
			_ = os.Remove(s.blobPath(id))
			_ = os.Remove(s.thumbPath(id))
			removed++
		}
		if len(ids) < 200 {
			break
		}
	}
	if entries, err := os.ReadDir(filepath.Join(s.filesRoot, "uploads")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(s.filesRoot, "uploads", e.Name())
			data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
			var sess uploadSession
			if err != nil {
				if info, serr := e.Info(); serr == nil && now.Sub(info.ModTime()) > uploadSessionTTL {
					_ = os.RemoveAll(dir)
				}
				continue
			}
			if json.Unmarshal(data, &sess) != nil || sess.ExpiresAt <= nowMs {
				_ = os.RemoveAll(dir)
			}
		}
	}
	_ = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowMs)
		return err
	})
	return removed
}

func (s *Server) RunSweeper(ctx context.Context) {
	s.Sweep(ctx)
	t := time.NewTicker(max(s.cfg.SweepInterval, time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep(ctx)
		}
	}
}

// ImportLegacyFiles migrates non-expired files created by the legacy flat-file Hoard
// (/data/<id>/{meta.json,blob} and /data/t/<tenant>/<id>/{meta.json,blob}) into SQLite
// under the oldest account so they appear in the console while keeping /t/<tenant>/f/<id>
// and /f/<id> links working without duplicating blob storage.
func (s *Server) ImportLegacyFiles(ctx context.Context) int {
	var ownerID string
	if err := s.db.sql.QueryRowContext(ctx, `SELECT id FROM users ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		return 0
	}
	type candidate struct{ dir, id string }
	var items []candidate
	if entries, err := os.ReadDir(s.cfg.DataDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || name == "files" || name == "t" || !validID(name) {
				continue
			}
			dir := filepath.Join(s.cfg.DataDir, name)
			if _, err := os.Stat(filepath.Join(dir, "meta.json")); err == nil {
				items = append(items, candidate{dir: dir, id: name})
			}
		}
	}
	tRoot := filepath.Join(s.cfg.DataDir, "t")
	if tenants, err := os.ReadDir(tRoot); err == nil {
		for _, te := range tenants {
			if !te.IsDir() || !validLegacyToken(te.Name()) {
				continue
			}
			tDir := filepath.Join(tRoot, te.Name())
			entries, err := os.ReadDir(tDir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || !validID(e.Name()) {
					continue
				}
				dir := filepath.Join(tDir, e.Name())
				if _, err := os.Stat(filepath.Join(dir, "meta.json")); err == nil {
					items = append(items, candidate{dir: dir, id: e.Name()})
				}
			}
		}
	}
	if len(items) == 0 {
		return 0
	}

	now := s.now()
	imported := 0
	for _, it := range items {
		raw, err := os.ReadFile(filepath.Join(it.dir, "meta.json"))
		if err != nil {
			continue
		}
		var m struct {
			Filename    string    `json:"filename"`
			ContentType string    `json:"content_type"`
			UploadedAt  time.Time `json:"uploaded_at"`
			ExpiresAt   time.Time `json:"expires_at"`
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if !m.ExpiresAt.IsZero() && !now.Before(m.ExpiresAt) {
			continue
		}
		oldBlob := filepath.Join(it.dir, "blob")
		info, err := os.Stat(oldBlob)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		var exists int
		if s.db.sql.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ?`, it.id).Scan(&exists) == nil {
			continue
		}
		dst := s.blobPath(it.id)
		if _, err := os.Stat(dst); err == nil {
			continue
		}

		created := m.UploadedAt
		if created.IsZero() {
			created = info.ModTime()
		}
		var expMs *int64
		if !m.ExpiresAt.IsZero() && m.ExpiresAt.Sub(created) < 50*365*24*time.Hour {
			v := m.ExpiresAt.UnixMilli()
			expMs = &v
		}
		filename := CleanFilename(m.Filename)
		ct := strings.TrimSpace(m.ContentType)
		if ct == "" {
			ct = detectContentType(filename, "", nil)
		}

		if err := os.Rename(oldBlob, dst); err != nil {
			slog.Warn("legacy import rename failed", "id", it.id, "err", err)
			continue
		}
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO files (id, user_id, filename, content_type, size, sha256, expires_at, created_at)
				VALUES (?, ?, ?, ?, ?, '', ?, ?)`,
				it.id, ownerID, filename, ct, info.Size(), expMs, created.UnixMilli())
			return err
		}); err != nil {
			_ = os.Rename(dst, oldBlob)
			slog.Warn("legacy import insert failed", "id", it.id, "err", err)
			continue
		}
		_ = os.Remove(filepath.Join(it.dir, "meta.json"))
		_ = os.Remove(it.dir)
		imported++
	}
	if imported > 0 {
		slog.Info("imported legacy files", "count", imported, "user_id", ownerID)
	}
	return imported
}
