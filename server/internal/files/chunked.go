package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/store"
)

const (
	uploadSessionTTL = 2 * time.Hour
	maxChunkCount    = 10_000
)

// UploadSession tracks an in-progress chunked upload on disk.
type UploadSession struct {
	UploadID     string `json:"uploadId"`
	OrgID        string `json:"orgId"`
	UserID       string `json:"userId"`
	Filename     string `json:"filename"`
	ContentType  string `json:"contentType"`
	TTLSpec      string `json:"ttlSpec"`
	DeclaredSize int64  `json:"declaredSize"`
	ChunkSize    int64  `json:"chunkSize"`
	CreatedAt    int64  `json:"createdAt"`
	ExpiresAt    int64  `json:"expiresAt"`
}

func chunkPath(dir string, index int) string {
	return filepath.Join(dir, fmt.Sprintf("chunk-%06d", index))
}

func metaPath(dir string) string { return filepath.Join(dir, "meta.json") }

// InitChunked starts a chunked upload session after checking size, TTL and quota.
func (s *Service) InitChunked(ctx context.Context, orgID, userID, filename, contentType, ttlSpec string, declaredSize int64) (*UploadSession, error) {
	if declaredSize < 0 {
		return nil, userErr("invalid", "File size must be non-negative.")
	}
	if declaredSize > s.cfg.MaxUploadBytes {
		return nil, ErrTooLarge
	}
	now := s.now()
	if _, err := s.resolveExpiry(ctx, s.st.DB(), orgID, ttlSpec, now); err != nil {
		return nil, err
	}
	if declaredSize > 0 {
		if err := s.checkQuota(ctx, s.st.DB(), orgID, declaredSize); err != nil {
			return nil, err
		}
	}
	chunkSize := int64(config.DefaultChunkSizeBytes)
	if chunkSize > s.cfg.MaxChunkBytes {
		chunkSize = s.cfg.MaxChunkBytes
	}
	sess := &UploadSession{
		UploadID:     "upl_" + RandomID() + RandomID(),
		OrgID:        orgID,
		UserID:       userID,
		Filename:     CleanFilename(filename),
		ContentType:  strings.TrimSpace(contentType),
		TTLSpec:      strings.TrimSpace(ttlSpec),
		DeclaredSize: declaredSize,
		ChunkSize:    chunkSize,
		CreatedAt:    now.UnixMilli(),
		ExpiresAt:    now.Add(uploadSessionTTL).UnixMilli(),
	}
	dir := s.uploadDir(sess.UploadID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	data, err := json.Marshal(sess)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := os.WriteFile(metaPath(dir), data, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return sess, nil
}

func (s *Service) loadSession(orgID, uploadID string) (*UploadSession, string, error) {
	if !strings.HasPrefix(uploadID, "upl_") || !ValidID(uploadID) {
		return nil, "", store.ErrNotFound
	}
	dir := s.uploadDir(uploadID)
	data, err := os.ReadFile(metaPath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", store.ErrNotFound
		}
		return nil, "", err
	}
	var sess UploadSession
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, "", store.ErrNotFound
	}
	if sess.OrgID != orgID {
		return nil, "", store.ErrNotFound
	}
	if sess.ExpiresAt <= s.now().UnixMilli() {
		_ = os.RemoveAll(dir)
		return nil, "", store.ErrNotFound
	}
	return &sess, dir, nil
}

// PutChunk writes one 0-based chunk idempotently (safe to retry).
func (s *Service) PutChunk(ctx context.Context, orgID, uploadID string, index int, body io.Reader) (int64, error) {
	if index < 0 || index >= maxChunkCount {
		return 0, userErr("invalid", "Chunk index must be between 0 and %d.", maxChunkCount-1)
	}
	_, dir, err := s.loadSession(orgID, uploadID)
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".chunk-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	n, err := io.Copy(tmp, io.LimitReader(body, s.cfg.MaxChunkBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return 0, ErrTooLarge
		}
		return 0, err
	}
	if n > s.cfg.MaxChunkBytes {
		return 0, ErrTooLarge
	}
	if err := os.Rename(tmpName, chunkPath(dir, index)); err != nil {
		return 0, err
	}
	cleanup = false
	return n, nil
}

// CompleteChunked assembles chunks 0..chunks-1 into one file blob, commits it
// to the database with quota accounting, and cleans up the upload session.
func (s *Service) CompleteChunked(ctx context.Context, orgID, uploadID string, chunks int) (*File, int64, error) {
	if chunks <= 0 || chunks > maxChunkCount {
		return nil, 0, userErr("invalid", "Chunk count must be between 1 and %d.", maxChunkCount)
	}
	sess, dir, err := s.loadSession(orgID, uploadID)
	if err != nil {
		return nil, 0, err
	}

	// Verify all chunks exist before assembling.
	for i := 0; i < chunks; i++ {
		if _, err := os.Stat(chunkPath(dir, i)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, 0, userErr("missing_chunk", "Missing chunk %d of %d.", i, chunks)
			}
			return nil, 0, err
		}
	}

	tmp, err := os.CreateTemp(s.tmpDir(), "assemble-*")
	if err != nil {
		return nil, 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	var sniffBuf [512]byte
	sniffN := 0
	var total int64
	buf := make([]byte, 128*1024)

	for i := 0; i < chunks; i++ {
		cf, err := os.Open(chunkPath(dir, i))
		if err != nil {
			_ = tmp.Close()
			return nil, 0, err
		}
		for {
			n, rerr := cf.Read(buf)
			if n > 0 {
				if sniffN < len(sniffBuf) {
					sniffN += copy(sniffBuf[sniffN:], buf[:n])
				}
				total += int64(n)
				if total > s.cfg.MaxUploadBytes {
					_ = cf.Close()
					_ = tmp.Close()
					return nil, 0, ErrTooLarge
				}
				if _, werr := tmp.Write(buf[:n]); werr != nil {
					_ = cf.Close()
					_ = tmp.Close()
					return nil, 0, werr
				}
				_, _ = h.Write(buf[:n])
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				_ = cf.Close()
				_ = tmp.Close()
				return nil, 0, rerr
			}
		}
		_ = cf.Close()
	}
	if err := tmp.Close(); err != nil {
		return nil, 0, err
	}

	now := s.now()
	exp, err := s.resolveExpiry(ctx, s.st.DB(), orgID, sess.TTLSpec, now)
	if err != nil {
		return nil, 0, err
	}
	ct := DetectContentType(sess.Filename, sess.ContentType, sniffBuf[:sniffN])
	cleanup = false
	file, txid, err := s.commitStaged(ctx, orgID, sess.UserID, sess.Filename, ct, total, hex.EncodeToString(h.Sum(nil)), exp, tmpPath, now)
	if err != nil {
		return nil, 0, err
	}
	_ = os.RemoveAll(dir)
	return file, txid, nil
}

// AbortChunked removes an unfinished chunked upload session.
func (s *Service) AbortChunked(ctx context.Context, orgID, uploadID string) error {
	_, dir, err := s.loadSession(orgID, uploadID)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func (s *Service) sweepUploadSessions(now time.Time) {
	entries, err := os.ReadDir(s.uploadsDir())
	if err != nil {
		return
	}
	nowMs := now.UnixMilli()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(s.uploadsDir(), e.Name())
		data, err := os.ReadFile(metaPath(dir))
		if err != nil {
			if info, serr := e.Info(); serr == nil && now.Sub(info.ModTime()) > uploadSessionTTL {
				_ = os.RemoveAll(dir)
			}
			continue
		}
		var sess UploadSession
		if json.Unmarshal(data, &sess) != nil || sess.ExpiresAt <= nowMs {
			_ = os.RemoveAll(dir)
		}
	}
}
