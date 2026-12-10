package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	uploadsDirName        = ".uploads"
	sessionName           = "session.json"
	chunkPrefix           = "chunk-"
	uploadIDBytes         = 16
	maxChunkCount         = 10000
	recommendedChunkBytes = 50 << 20 // 50 MiB: safely under Cloudflare's 100 MB body limit
)

type uploadSession struct {
	ID           string    `json:"id"`
	Filename     string    `json:"filename"`
	TTL          string    `json:"ttl,omitempty"`
	ExpectedSize *int64    `json:"expected_size,omitempty"`
	Uploader     string    `json:"uploader"`
	CreatedAt    time.Time `json:"created_at"`
}

// uploadLocker serializes mutations on a given upload session ID while allowing
// independent sessions and chunk body streaming to run concurrently.
type uploadLocker struct {
	mu    sync.Mutex
	locks map[string]*lockEntry
}

type lockEntry struct {
	mu   sync.Mutex
	refs int
}

func (l *uploadLocker) lock(key string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*lockEntry)
	}
	e, ok := l.locks[key]
	if !ok {
		e = &lockEntry{}
		l.locks[key] = e
	}
	e.refs++
	l.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		l.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(l.locks, key)
		}
		l.mu.Unlock()
	}
}

func validUploadID(id string) bool {
	if len(id) != uploadIDBytes*2 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func randomUploadID() (string, error) {
	b := make([]byte, uploadIDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Store) uploadDir(tenant, id string) string {
	return filepath.Join(s.tenantDir(tenant), uploadsDirName, id)
}

func chunkFilename(index int) string {
	return fmt.Sprintf("%s%06d", chunkPrefix, index)
}

func parseChunkFilename(name string) (int, bool) {
	if !strings.HasPrefix(name, chunkPrefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(name, chunkPrefix))
	if err != nil || n < 0 || n >= maxChunkCount {
		return 0, false
	}
	if chunkFilename(n) != name {
		return 0, false
	}
	return n, true
}

func (s *Store) createUploadSession(tenant string, sess *uploadSession) (string, error) {
	base := filepath.Join(s.tenantDir(tenant), uploadsDirName)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	for range 8 {
		id, err := randomUploadID()
		if err != nil {
			return "", err
		}
		dir := filepath.Join(base, id)
		if err := os.Mkdir(dir, 0o755); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", err
		}
		sess.ID = id
		data, err := json.MarshalIndent(sess, "", "  ")
		if err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, sessionName), data, 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
		return id, nil
	}
	return "", errors.New("could not allocate upload id")
}

func (s *Store) loadUploadSession(tenant, id string) (*uploadSession, error) {
	data, err := os.ReadFile(filepath.Join(s.uploadDir(tenant, id), sessionName))
	if err != nil {
		return nil, err
	}
	var sess uploadSession
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

type chunkInfo struct {
	index int
	path  string
	size  int64
}

func listChunks(dir string) ([]chunkInfo, int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	var chunks []chunkInfo
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		idx, ok := parseChunkFilename(e.Name())
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, 0, err
		}
		chunks = append(chunks, chunkInfo{
			index: idx,
			path:  filepath.Join(dir, e.Name()),
			size:  info.Size(),
		})
		total += info.Size()
	}
	sort.Slice(chunks, func(i, j int) bool { return chunks[i].index < chunks[j].index })
	return chunks, total, nil
}

// chunkFilesReader streams a sequence of chunk files in order, keeping at most
// one file descriptor open at a time.
type chunkFilesReader struct {
	paths []string
	cur   *os.File
}

func (r *chunkFilesReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			if len(r.paths) == 0 {
				return 0, io.EOF
			}
			f, err := os.Open(r.paths[0])
			if err != nil {
				return 0, err
			}
			r.paths = r.paths[1:]
			r.cur = f
		}
		n, err := r.cur.Read(p)
		if errors.Is(err, io.EOF) {
			_ = r.cur.Close()
			r.cur = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (r *chunkFilesReader) Close() error {
	if r.cur != nil {
		err := r.cur.Close()
		r.cur = nil
		return err
	}
	return nil
}

func (s *Store) sweepUploads(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !validUploadID(e.Name()) {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		newest := now.Add(-2 * orphanGrace)
		if info, err := e.Info(); err == nil {
			newest = info.ModTime()
		}
		if files, err := os.ReadDir(subDir); err == nil {
			for _, f := range files {
				if info, err := f.Info(); err == nil && info.ModTime().After(newest) {
					newest = info.ModTime()
				}
			}
		}
		if now.Sub(newest) > orphanGrace {
			_ = os.RemoveAll(subDir)
		}
	}
}

type chunkedInitRequest struct {
	Filename string `json:"filename"`
	TTL      string `json:"ttl"`
	Size     *int64 `json:"size"`
}

type chunkedInitResponse struct {
	UploadID              string `json:"upload_id"`
	Filename              string `json:"filename"`
	MaxUploadBytes        int64  `json:"max_upload_bytes"`
	RecommendedChunkBytes int64  `json:"recommended_chunk_bytes"`
}

// POST /uploads or POST /t/{tenant}/uploads
// Starts a chunked upload session so multi-GB files can upload in <100 MB parts.
func (s *Server) handleChunkedInit(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	tenant := tenantNameOf(t)
	_, _, maxBytes := t.effectiveLimits(s.cfg)

	var req chunkedInitRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	if req.Filename == "" {
		req.Filename = r.URL.Query().Get("filename")
	}
	if req.TTL == "" {
		req.TTL = r.URL.Query().Get("ttl")
	}
	if req.Size == nil {
		if raw := r.URL.Query().Get("size"); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "invalid size")
				return
			}
			req.Size = &v
		}
	}
	if req.Size != nil {
		if *req.Size < 0 {
			writeErr(w, http.StatusBadRequest, "invalid size")
			return
		}
		if *req.Size > maxBytes {
			writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
			return
		}
	}

	filename := sanitizeFilename(req.Filename)
	sess := &uploadSession{
		Filename:     filename,
		TTL:          req.TTL,
		ExpectedSize: req.Size,
		Uploader:     uploader(r),
		CreatedAt:    time.Now().UTC(),
	}
	id, err := s.store.createUploadSession(tenant, sess)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not start upload")
		return
	}

	recChunk := int64(recommendedChunkBytes)
	if maxBytes > 0 && maxBytes < recChunk {
		recChunk = maxBytes
	}
	writeJSON(w, http.StatusCreated, chunkedInitResponse{
		UploadID:              id,
		Filename:              filename,
		MaxUploadBytes:        maxBytes,
		RecommendedChunkBytes: recChunk,
	})
}

type chunkPutResponse struct {
	UploadID      string `json:"upload_id"`
	Index         int    `json:"index"`
	Size          int64  `json:"size"`
	ReceivedBytes int64  `json:"received_bytes"`
}

// PUT /uploads/{id}/chunks/{index} or PUT /t/{tenant}/uploads/{id}/chunks/{index}
// Stores one 0-based chunk. Repeating the same index atomically replaces it.
func (s *Server) handleChunkedPut(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	tenant := tenantNameOf(t)
	_, _, maxBytes := t.effectiveLimits(s.cfg)

	id := r.PathValue("id")
	if !validUploadID(id) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || idx < 0 || idx >= maxChunkCount {
		writeErr(w, http.StatusBadRequest, "invalid chunk index")
		return
	}
	if r.ContentLength > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}

	if _, err := s.store.loadUploadSession(tenant, id); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "could not read upload session")
		return
	}

	dir := s.store.uploadDir(tenant, id)
	tmp, err := os.CreateTemp(dir, ".chunk-*")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "could not store chunk")
		return
	}
	tmpPath := tmp.Name()
	keepTmp := false
	defer func() {
		_ = tmp.Close()
		if !keepTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	limited := &io.LimitedReader{R: r.Body, N: maxBytes + 1}
	size, err := io.Copy(tmp, limited)
	if err != nil {
		log.Printf("chunk upload %s[%d]: %v", id, idx, err)
		writeErr(w, http.StatusInternalServerError, "could not store chunk")
		return
	}
	if size > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not store chunk")
		return
	}

	unlock := s.store.uploadLocks.lock(tenant + "/" + id)
	defer unlock()

	sess, err := s.store.loadUploadSession(tenant, id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "could not read upload session")
		return
	}

	chunks, _, err := listChunks(dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not inspect chunks")
		return
	}
	var otherBytes int64
	for _, c := range chunks {
		if c.index != idx {
			otherBytes += c.size
		}
	}
	newTotal := otherBytes + size
	if newTotal > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	if sess.ExpectedSize != nil && newTotal > *sess.ExpectedSize {
		writeErr(w, http.StatusBadRequest, "uploaded bytes exceed declared size")
		return
	}

	dest := filepath.Join(dir, chunkFilename(idx))
	if err := os.Rename(tmpPath, dest); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save chunk")
		return
	}
	keepTmp = true

	writeJSON(w, http.StatusOK, chunkPutResponse{
		UploadID:      id,
		Index:         idx,
		Size:          size,
		ReceivedBytes: newTotal,
	})
}

type chunkedCompleteRequest struct {
	Chunks *int `json:"chunks"`
}

// POST /uploads/{id}/complete or POST /t/{tenant}/uploads/{id}/complete
// Assembles uploaded chunks into a published file and removes the session.
func (s *Server) handleChunkedComplete(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	tenant := tenantNameOf(t)
	defTTL, maxTTL, maxBytes := t.effectiveLimits(s.cfg)

	id := r.PathValue("id")
	if !validUploadID(id) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}

	var req chunkedCompleteRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	if req.Chunks != nil && (*req.Chunks < 0 || *req.Chunks > maxChunkCount) {
		writeErr(w, http.StatusBadRequest, "invalid chunks count")
		return
	}

	unlock := s.store.uploadLocks.lock(tenant + "/" + id)
	defer unlock()

	sess, err := s.store.loadUploadSession(tenant, id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "could not read upload session")
		return
	}

	uploadDir := s.store.uploadDir(tenant, id)
	chunks, total, err := listChunks(uploadDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read chunks")
		return
	}
	if req.Chunks != nil {
		if len(chunks) != *req.Chunks {
			writeErr(w, http.StatusBadRequest, "missing or unexpected chunks")
			return
		}
	} else if len(chunks) == 0 && (sess.ExpectedSize == nil || *sess.ExpectedSize != 0) {
		writeErr(w, http.StatusBadRequest, "no chunks uploaded")
		return
	}
	paths := make([]string, len(chunks))
	for i, c := range chunks {
		if c.index != i {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("missing chunk %d", i))
			return
		}
		paths[i] = c.path
	}
	if total > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	if sess.ExpectedSize != nil && total != *sess.ExpectedSize {
		writeErr(w, http.StatusBadRequest, "uploaded size does not match declared size")
		return
	}

	fileID, fileDir, err := s.store.createDir(tenant)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not allocate storage")
		return
	}
	cleanup := func() { _ = os.RemoveAll(fileDir) }

	reader := &chunkFilesReader{paths: paths}
	size, head, err := writeBlob(fileDir, reader, maxBytes)
	_ = reader.Close()
	if err != nil {
		cleanup()
		if errors.Is(err, errTooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
			return
		}
		log.Printf("complete upload %s: %v", id, err)
		writeErr(w, http.StatusInternalServerError, "could not assemble file")
		return
	}

	ttlReq := r.URL.Query().Get("ttl")
	if ttlReq == "" {
		ttlReq = sess.TTL
	}
	ttl := resolveTTL(ttlReq, defTTL, maxTTL)
	now := time.Now()
	up := sess.Uploader
	if up == "" {
		up = uploader(r)
	}
	meta := &Meta{
		ID:          fileID,
		Filename:    sess.Filename,
		ContentType: contentTypeFor(sess.Filename, head),
		Size:        size,
		Uploader:    up,
		UploadedAt:  now,
		ExpiresAt:   now.Add(ttl),
	}
	if err := s.store.saveMeta(fileDir, meta); err != nil {
		cleanup()
		writeErr(w, http.StatusInternalServerError, "could not store metadata")
		return
	}

	_ = os.RemoveAll(uploadDir)
	s.writeUploadResult(w, r, tenant, meta, ttl)
}

// DELETE /uploads/{id} or DELETE /t/{tenant}/uploads/{id}
// Aborts an in-progress chunked upload and deletes its temporary chunks.
func (s *Server) handleChunkedAbort(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	tenant := tenantNameOf(t)

	id := r.PathValue("id")
	if !validUploadID(id) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}

	unlock := s.store.uploadLocks.lock(tenant + "/" + id)
	defer unlock()

	if _, err := s.store.loadUploadSession(tenant, id); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "could not read upload session")
		return
	}
	_ = os.RemoveAll(s.store.uploadDir(tenant, id))
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}
