package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

const (
	idAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	idLength   = 10
)

// ErrTooLarge marks an upload or chunk exceeding its configured byte cap.
var ErrTooLarge = errors.New("upload too large")

// UserError carries a safe API error code and human message.
type UserError struct {
	Code string
	Msg  string
}

func (e *UserError) Error() string { return e.Msg }

func userErr(code, format string, args ...any) error {
	return &UserError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// Service owns standalone file storage, uploads, expiry sweeps and public lookups.
type Service struct {
	st       *store.Store
	root     string
	cfg      config.Files
	defaults quota.Limits
	urlFor   func(id, filename string) string
	now      func() time.Time
}

func NewService(st *store.Store, root string, cfg config.Files, defaults quota.Limits, urlFor func(id, filename string) string) (*Service, error) {
	for _, sub := range []string{"blobs", "tmp", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o750); err != nil {
			return nil, err
		}
	}
	return &Service{st: st, root: root, cfg: cfg, defaults: defaults, urlFor: urlFor, now: time.Now}, nil
}

func (s *Service) blobPath(id string) string  { return filepath.Join(s.root, "blobs", id) }
func (s *Service) tmpDir() string             { return filepath.Join(s.root, "tmp") }
func (s *Service) uploadsDir() string         { return filepath.Join(s.root, "uploads") }
func (s *Service) uploadDir(id string) string { return filepath.Join(s.root, "uploads", id) }
func (s *Service) Config() config.Files       { return s.cfg }

func (s *Service) decorate(f *File) *File {
	if f != nil && s.urlFor != nil {
		f.URL = s.urlFor(f.ID, f.Filename)
	}
	return f
}

func RandomID() string {
	b := make([]byte, idLength)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(b)
}

func ValidID(id string) bool {
	if len(id) < 6 || len(id) > 32 {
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
	runes := []rune(clean)
	if len(runes) > 180 {
		ext := []rune(path.Ext(clean))
		if len(ext) > 0 && len(ext) <= 24 {
			return string(runes[:180-len(ext)]) + string(ext)
		}
		return string(runes[:180])
	}
	return clean
}

func (s *Service) ValidateTTL(raw string) (time.Duration, string, error) {
	dur, never, err := config.ParseTTL(raw)
	if err != nil {
		return 0, "", userErr("invalid_ttl", "Expiry must be a duration like 1h, 24h, 3d, 7d, 30d, or never.")
	}
	if never {
		if !s.cfg.AllowNeverExpire {
			return 0, "", userErr("invalid_ttl", "Files on this server must have an expiry.")
		}
		return 0, "never", nil
	}
	if dur < time.Minute {
		return 0, "", userErr("invalid_ttl", "Expiry must be at least 1 minute.")
	}
	if s.cfg.MaxTTL > 0 && dur > s.cfg.MaxTTL {
		return 0, "", userErr("invalid_ttl", "Expiry exceeds the server maximum of %s.", config.FormatTTL(s.cfg.MaxTTL))
	}
	return dur, config.FormatTTL(dur), nil
}

func (s *Service) resolveExpiry(ctx context.Context, q store.Q, orgID, requestedTTL string, now time.Time) (*int64, error) {
	if strings.TrimSpace(requestedTTL) != "" {
		dur, _, err := s.ValidateTTL(requestedTTL)
		if err != nil || dur == 0 {
			return nil, err
		}
		exp := now.Add(dur).UnixMilli()
		return &exp, nil
	}
	if org, err := store.OrgByID(ctx, q, orgID); err == nil && strings.TrimSpace(org.DefaultFileTTL) != "" {
		if dur, never, perr := config.ParseTTL(org.DefaultFileTTL); perr == nil {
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

func (s *Service) checkQuota(ctx context.Context, q store.Q, orgID string, adding int64) error {
	o, err := store.GetOverrides(ctx, q, orgID)
	if err != nil {
		return err
	}
	u, err := store.GetUsage(ctx, q, orgID)
	if err != nil {
		return err
	}
	return quota.CheckAdd(u, quota.Effective(o, s.defaults), quota.Storage, adding)
}

func (s *Service) List(ctx context.Context, orgID string) ([]*File, error) {
	list, err := listOrgFiles(ctx, s.st.DB(), orgID, s.now().UnixMilli())
	for _, f := range list {
		s.decorate(f)
	}
	return list, err
}

func (s *Service) GetPublic(ctx context.Context, id string) (*File, string, error) {
	if !ValidID(id) {
		return nil, "", store.ErrNotFound
	}
	f, err := fileByID(ctx, s.st.DB(), id)
	if err != nil {
		return nil, "", err
	}
	if f.ExpiresAt != nil && *f.ExpiresAt <= s.now().UnixMilli() {
		return nil, "", store.ErrNotFound
	}
	return s.decorate(f), s.blobPath(f.ID), nil
}

func (s *Service) Upload(ctx context.Context, orgID, userID, filename, declaredCT, ttlSpec string, body io.Reader, maxBytes int64) (*File, int64, error) {
	cleanName := CleanFilename(filename)
	now := s.now()
	exp, err := s.resolveExpiry(ctx, s.st.DB(), orgID, ttlSpec, now)
	if err != nil {
		return nil, 0, err
	}
	if maxBytes <= 0 || maxBytes > s.cfg.MaxUploadBytes {
		maxBytes = s.cfg.MaxUploadBytes
	}
	tmpPath, size, sum, head, err := s.spoolReader(body, maxBytes)
	if err != nil {
		return nil, 0, err
	}
	return s.commitStaged(ctx, orgID, userID, cleanName, DetectContentType(cleanName, declaredCT, head), size, sum, exp, tmpPath, now)
}

// headCapture retains the first 512 bytes written to it for MIME sniffing.
type headCapture struct{ buf bytes.Buffer }

func (h *headCapture) Write(p []byte) (int, error) {
	if rem := 512 - h.buf.Len(); rem > 0 {
		h.buf.Write(p[:min(len(p), rem)])
	}
	return len(p), nil
}

// spoolReader streams r to a temp file while hashing and capturing the first
// 512 bytes for sniffing. Shared by direct uploads and chunk assembly.
func (s *Service) spoolReader(r io.Reader, maxBytes int64) (tmpPath string, size int64, sum string, head []byte, err error) {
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
			return "", 0, "", nil, ErrTooLarge
		}
		return "", 0, "", nil, err
	}
	if n > maxBytes {
		return "", 0, "", nil, ErrTooLarge
	}
	cleanup = false
	return tmpPath, n, hex.EncodeToString(hasher.Sum(nil)), hc.buf.Bytes(), nil
}

func (s *Service) commitStaged(ctx context.Context, orgID, userID, filename, contentType string, size int64, sum string, expiresAt *int64, stagedPath string, now time.Time) (*File, int64, error) {
	id := RandomID()
	dst := s.blobPath(id)
	if err := os.Rename(stagedPath, dst); err != nil {
		_ = os.Remove(stagedPath)
		return nil, 0, err
	}
	nowMs := now.UnixMilli()
	rec := &File{
		ID: id, OrgID: orgID, UploadedBy: userID, Filename: filename, ContentType: contentType,
		Size: size, SHA256: sum, ExpiresAt: expiresAt, CreatedAt: nowMs, UpdatedAt: nowMs,
	}
	var loaded *File
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if err := s.checkQuota(ctx, tx, orgID, size); err != nil {
			return err
		}
		if err := insertFile(ctx, tx, rec); err != nil {
			return err
		}
		if err := store.RecomputeOrgUsage(ctx, tx, orgID, nowMs); err != nil {
			return err
		}
		var err error
		loaded, err = fileInOrg(ctx, tx, orgID, id)
		return err
	})
	if err != nil {
		_ = os.Remove(dst)
		return nil, 0, err
	}
	return s.decorate(loaded), txid, nil
}

func (s *Service) UpdateExpiry(ctx context.Context, orgID, id, ttl string) (*File, int64, error) {
	now := s.now()
	nowMs := now.UnixMilli()
	var updated *File
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		cur, err := fileInOrg(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		if cur.ExpiresAt != nil && *cur.ExpiresAt <= nowMs {
			return store.ErrNotFound
		}
		exp, err := s.resolveExpiry(ctx, tx, orgID, ttl, now)
		if err != nil {
			return err
		}
		if err := updateFileExpiry(ctx, tx, orgID, id, exp, nowMs); err != nil {
			return err
		}
		updated, err = fileInOrg(ctx, tx, orgID, id)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return s.decorate(updated), txid, nil
}

func (s *Service) Delete(ctx context.Context, orgID, id string) (int64, error) {
	nowMs := s.now().UnixMilli()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		if err := deleteFileRow(ctx, tx, orgID, id); err != nil {
			return err
		}
		return store.RecomputeOrgUsage(ctx, tx, orgID, nowMs)
	})
	if err != nil {
		return 0, err
	}
	_ = os.Remove(s.blobPath(id))
	return txid, nil
}

func (s *Service) SetOrgDefaultTTL(ctx context.Context, orgID, rawTTL string) (string, int64, error) {
	spec := strings.TrimSpace(rawTTL)
	if spec != "" {
		_, normalized, err := s.ValidateTTL(spec)
		if err != nil {
			return "", 0, err
		}
		spec = normalized
	}
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.SetOrgDefaultFileTTL(ctx, tx, orgID, spec, s.now().UnixMilli())
	})
	return spec, txid, err
}

func (s *Service) Sweep(ctx context.Context) int {
	now := s.now()
	nowMs := now.UnixMilli()
	removed := 0
	for {
		expired, err := listExpiredFiles(ctx, s.st.DB(), nowMs, 200)
		if err != nil || len(expired) == 0 {
			if err != nil {
				slog.Warn("files sweep list", "err", err)
			}
			break
		}
		orgs := map[string]bool{}
		_, err = s.st.Write(ctx, func(tx store.Tx) error {
			for _, row := range expired {
				if err := deleteFileRow(ctx, tx, row.OrgID, row.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				orgs[row.OrgID] = true
			}
			for orgID := range orgs {
				if err := store.RecomputeOrgUsage(ctx, tx, orgID, nowMs); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			slog.Warn("files sweep delete", "err", err)
			break
		}
		for _, row := range expired {
			_ = os.Remove(s.blobPath(row.ID))
			removed++
		}
		if len(expired) < 200 {
			break
		}
	}
	s.sweepUploadSessions(now)
	return removed
}

func (s *Service) Run(ctx context.Context) {
	interval := max(s.cfg.SweepInterval, time.Second)
	s.Sweep(ctx)
	t := time.NewTicker(interval)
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

var knownContentTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".heic": "image/heic", ".svg": "image/svg+xml",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
	".pdf": "application/pdf", ".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".json": "application/json", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".csv": "text/csv; charset=utf-8",
	".zip": "application/zip", ".gz": "application/gzip",
}

func DetectContentType(filename, declared string, head []byte) string {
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
