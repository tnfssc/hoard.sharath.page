// Package files implements standalone per-org file hosting (direct and chunked
// uploads, configurable TTL expiry, storage quota enforcement, and safe public
// /f/{id}/{filename} serving).
package files

import (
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

var (
	// ErrTooLarge marks an upload or chunk exceeding its configured byte cap.
	ErrTooLarge = errors.New("upload too large")
	// ErrInvalid marks a user-fixable validation error.
	ErrInvalid = errors.New("invalid request")
)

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

// NewService prepares DATA_DIR/files directories and returns a ready Service.
func NewService(st *store.Store, root string, cfg config.Files, defaults quota.Limits, urlFor func(id, filename string) string) (*Service, error) {
	for _, sub := range []string{"blobs", "tmp", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0o750); err != nil {
			return nil, err
		}
	}
	return &Service{
		st:       st,
		root:     root,
		cfg:      cfg,
		defaults: defaults,
		urlFor:   urlFor,
		now:      time.Now,
	}, nil
}

func (s *Service) blobPath(id string) string  { return filepath.Join(s.root, "blobs", id) }
func (s *Service) tmpDir() string             { return filepath.Join(s.root, "tmp") }
func (s *Service) uploadsDir() string         { return filepath.Join(s.root, "uploads") }
func (s *Service) uploadDir(id string) string { return filepath.Join(s.root, "uploads", id) }
func (s *Service) decorate(f *File) *File {
	if f != nil && s.urlFor != nil {
		f.URL = s.urlFor(f.ID, f.Filename)
	}
	return f
}

// Config returns the active file configuration.
func (s *Service) Config() config.Files { return s.cfg }

// RandomID generates a 10-character base62 unguessable identifier (~59.5 bits).
func RandomID() string {
	b := make([]byte, idLength)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, idLength)
	for i := range out {
		out[i] = idAlphabet[int(b[i])%len(idAlphabet)]
	}
	return string(out)
}

// ValidID reports whether id has the shape produced by RandomID (alphanumeric, 6..32 chars).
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

// CleanFilename sanitizes an arbitrary filename into a safe single path segment.
func CleanFilename(raw string) string {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = path.Base(strings.TrimSpace(s))
	if s == "." || s == ".." || s == "/" || s == "" {
		return "file"
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' || r == '\r' || r == '\n' {
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(strings.TrimLeft(b.String(), "."))
	if clean == "" {
		return "file"
	}
	runes := []rune(clean)
	if len(runes) > 180 {
		ext := path.Ext(clean)
		extRunes := []rune(ext)
		if len(extRunes) > 0 && len(extRunes) <= 24 {
			clean = string(runes[:180-len(extRunes)]) + ext
		} else {
			clean = string(runes[:180])
		}
	}
	return clean
}

// ValidateTTL checks a TTL string against server policy and returns the
// normalized spec ("never", "3d", "24h", ...) and duration (0 for never).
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

// resolveExpiry computes expires_at (unix ms, or nil for never) from an
// optional per-upload ttl, falling back to the org's default, then server default.
func (s *Service) resolveExpiry(ctx context.Context, q store.Q, orgID, requestedTTL string, now time.Time) (*int64, error) {
	if strings.TrimSpace(requestedTTL) != "" {
		dur, _, err := s.ValidateTTL(requestedTTL)
		if err != nil {
			return nil, err
		}
		if dur == 0 {
			return nil, nil
		}
		exp := now.Add(dur).UnixMilli()
		return &exp, nil
	}
	// Check org-level default override.
	if org, err := store.OrgByID(ctx, q, orgID); err == nil && strings.TrimSpace(org.DefaultFileTTL) != "" {
		if dur, never, perr := config.ParseTTL(org.DefaultFileTTL); perr == nil {
			if never {
				if s.cfg.AllowNeverExpire {
					return nil, nil
				}
			} else {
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
	limits := quota.Effective(o, s.defaults)
	return quota.CheckAdd(u, limits, quota.Storage, adding)
}

// List returns active (unexpired) files in orgID, newest first.
func (s *Service) List(ctx context.Context, orgID string) ([]*File, error) {
	list, err := listOrgFiles(ctx, s.st.DB(), orgID, s.now().UnixMilli())
	if err != nil {
		return nil, err
	}
	for _, f := range list {
		s.decorate(f)
	}
	return list, nil
}

// GetPublic returns a file for public serving if it exists and has not expired.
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

// Upload streams body to disk, validates size/TTL/quota, commits the file row,
// and returns the saved file plus change-log txid.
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

	tmpPath, size, sum, head, err := s.spoolFile(body, maxBytes)
	if err != nil {
		return nil, 0, err
	}
	ct := DetectContentType(cleanName, declaredCT, head)
	return s.commitStaged(ctx, orgID, userID, cleanName, ct, size, sum, exp, tmpPath, now)
}

func (s *Service) spoolFile(body io.Reader, maxBytes int64) (tmpPath string, size int64, sum string, head []byte, err error) {
	tmp, err := os.CreateTemp(s.tmpDir(), "upload-*")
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

	h := sha256.New()
	var sniffBuf [512]byte
	sniffN := 0
	buf := make([]byte, 64*1024)
	limited := io.LimitReader(body, maxBytes+1)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if sniffN < len(sniffBuf) {
				cp := copy(sniffBuf[sniffN:], buf[:n])
				sniffN += cp
			}
			size += int64(n)
			if size > maxBytes {
				_ = tmp.Close()
				return "", 0, "", nil, ErrTooLarge
			}
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				return "", 0, "", nil, werr
			}
			_, _ = h.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = tmp.Close()
			var mbe *http.MaxBytesError
			if errors.As(rerr, &mbe) {
				return "", 0, "", nil, ErrTooLarge
			}
			return "", 0, "", nil, rerr
		}
	}
	if err := tmp.Close(); err != nil {
		return "", 0, "", nil, err
	}
	cleanup = false
	return tmpPath, size, hex.EncodeToString(h.Sum(nil)), sniffBuf[:sniffN], nil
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
		ID:          id,
		OrgID:       orgID,
		UploadedBy:  userID,
		Filename:    filename,
		ContentType: contentType,
		Size:        size,
		SHA256:      sum,
		ExpiresAt:   expiresAt,
		CreatedAt:   nowMs,
		UpdatedAt:   nowMs,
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

// Update edits a file's display filename and/or expiry.
func (s *Service) Update(ctx context.Context, orgID, id string, filename *string, ttl *string) (*File, int64, error) {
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
		nextName := cur.Filename
		if filename != nil {
			nextName = CleanFilename(*filename)
		}
		nextExp := cur.ExpiresAt
		if ttl != nil {
			exp, err := s.resolveExpiry(ctx, tx, orgID, *ttl, now)
			if err != nil {
				return err
			}
			nextExp = exp
		}
		if err := updateFileRow(ctx, tx, orgID, id, nextName, nextExp, nowMs); err != nil {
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

// Delete permanently removes a file from orgID and releases its storage quota.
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

// SetOrgDefaultTTL updates an org's default TTL override ("" inherits server default).
func (s *Service) SetOrgDefaultTTL(ctx context.Context, orgID, rawTTL string) (string, int64, error) {
	spec := strings.TrimSpace(rawTTL)
	if spec != "" {
		_, normalized, err := s.ValidateTTL(spec)
		if err != nil {
			return "", 0, err
		}
		spec = normalized
	}
	nowMs := s.now().UnixMilli()
	txid, err := s.st.Write(ctx, func(tx store.Tx) error {
		return store.SetOrgDefaultFileTTL(ctx, tx, orgID, spec, nowMs)
	})
	if err != nil {
		return "", 0, err
	}
	return spec, txid, nil
}

// Sweep deletes expired files (updating storage quotas) and stale chunked upload sessions.
func (s *Service) Sweep(ctx context.Context) int {
	now := s.now()
	nowMs := now.UnixMilli()
	removed := 0
	for {
		expired, err := listExpiredFiles(ctx, s.st.DB(), nowMs, 200)
		if err != nil {
			slog.Warn("files sweep list", "err", err)
			break
		}
		if len(expired) == 0 {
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

// Run sweeps expired files and abandoned upload sessions until ctx ends.
func (s *Service) Run(ctx context.Context) {
	interval := s.cfg.SweepInterval
	if interval <= 0 {
		interval = time.Minute
	}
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
	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".mov":  "video/quicktime",
	".webm": "video/webm",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".ogv":  "video/ogg",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".heic": "image/heic",
	".heif": "image/heif",
	".ico":  "image/x-icon",
	".svg":  "image/svg+xml",
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".ogg":  "audio/ogg",
	".wav":  "audio/wav",
	".flac": "audio/flac",
	".aac":  "audio/aac",
	".pdf":  "application/pdf",
	".html": "text/html; charset=utf-8",
	".htm":  "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".json": "application/json",
	".txt":  "text/plain; charset=utf-8",
	".log":  "text/plain; charset=utf-8",
	".md":   "text/markdown; charset=utf-8",
	".csv":  "text/csv; charset=utf-8",
	".xml":  "application/xml",
	".zip":  "application/zip",
	".gz":   "application/gzip",
	".tar":  "application/x-tar",
}

// DetectContentType resolves a file's MIME type from extension, Go's mime
// table, sniffing, and finally a safe declared type if generic.
func DetectContentType(filename, declared string, head []byte) string {
	ext := strings.ToLower(path.Ext(filename))
	if ct, ok := knownContentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	if len(head) > 0 {
		detected := http.DetectContentType(head)
		if detected != "application/octet-stream" {
			return detected
		}
	}
	if d := strings.TrimSpace(declared); d != "" && d != "application/octet-stream" {
		if mt, _, err := mime.ParseMediaType(d); err == nil && mt != "" {
			return mt
		}
	}
	return "application/octet-stream"
}
