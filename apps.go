package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	appFilesDir    = "files"
	appSniffLen    = 512
	maxBundleFiles = 2000
)

// appMethods lists every method the public app routes accept. Go's mux
// rejects a method-less pattern that overlaps the existing "GET /", so each
// method is registered explicitly.
var appMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
	http.MethodPatch, http.MethodDelete, http.MethodOptions,
}

var errBundle = errors.New("invalid bundle")

// AppMeta describes one tenant app. Stored as <root>/<tenant>/<id>/meta.json
// next to files/ (served bundle contents) and kv/ (runtime-owned).
type AppMeta struct {
	ID        string    `json:"id"`
	Uploader  string    `json:"uploader"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at"`
	FileCount int       `json:"file_count"`
	Size      int64     `json:"size"`
}

func (m *AppMeta) Expired(now time.Time) bool { return !now.Before(m.ExpiresAt) }

// AppStore keeps tenant apps under a single root directory. kv/ belongs to
// the function runtime: this store never reads or writes it, except that
// deleting an app removes it along with the rest of the app directory.
type AppStore struct {
	root string
	// mu serializes bundle swaps, single-file writes, deletes and meta
	// read-modify-write so that concurrent edits cannot lose updates.
	mu sync.Mutex
}

func NewAppStore(root string) (*AppStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &AppStore{root: root}, nil
}

func (a *AppStore) appDir(tenant, id string) string {
	return filepath.Join(a.root, tenant, id)
}

// create reserves a fresh collision-free app directory for a tenant.
func (a *AppStore) create(tenant string) (id, dir string, err error) {
	if !validTenantName(tenant) {
		return "", "", errTenantName
	}
	base := filepath.Join(a.root, tenant)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", "", err
	}
	for range 16 {
		id, err = randomID()
		if err != nil {
			return "", "", err
		}
		dir = filepath.Join(base, id)
		if err = os.Mkdir(dir, 0o755); err == nil {
			return id, dir, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", "", err
		}
	}
	return "", "", errors.New("could not allocate a free id")
}

// load returns the app's meta, or an error wrapping fs.ErrNotExist when the
// tenant or id is invalid or the app has no meta (missing or still being built).
func (a *AppStore) load(tenant, id string) (*AppMeta, error) {
	if !validTenantName(tenant) || !validID(id) {
		return nil, fs.ErrNotExist
	}
	return loadAppMeta(a.appDir(tenant, id))
}

func loadAppMeta(dir string) (*AppMeta, error) {
	data, err := os.ReadFile(filepath.Join(dir, metaName))
	if err != nil {
		return nil, err
	}
	var m AppMeta
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// saveAppMeta writes meta.json via temp file + rename so readers never see a
// partial file.
func saveAppMeta(dir string, m *AppMeta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, metaName))
}

// List returns unexpired apps for a tenant, newest first.
func (a *AppStore) List(tenant string, now time.Time) ([]*AppMeta, error) {
	out := []*AppMeta{}
	if !validTenantName(tenant) {
		return out, nil
	}
	entries, err := os.ReadDir(filepath.Join(a.root, tenant))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		m, err := loadAppMeta(a.appDir(tenant, e.Name()))
		if err != nil || m.Expired(now) {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// DeleteTenant removes all of a tenant's apps.
func (a *AppStore) DeleteTenant(tenant string) {
	if !validTenantName(tenant) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = os.RemoveAll(filepath.Join(a.root, tenant))
}

// Sweep removes expired apps and orphaned app directories (failed uploads
// whose newest entry is older than orphanGrace) across every tenant.
func (a *AppStore) Sweep(now time.Time) {
	tenants, err := os.ReadDir(a.root)
	if err != nil {
		return
	}
	for _, t := range tenants {
		if !t.IsDir() || !validTenantName(t.Name()) {
			continue
		}
		apps, err := os.ReadDir(filepath.Join(a.root, t.Name()))
		if err != nil {
			continue
		}
		for _, e := range apps {
			if e.IsDir() && validID(e.Name()) {
				a.sweepApp(filepath.Join(a.root, t.Name(), e.Name()), now)
			}
		}
	}
}

func (a *AppStore) sweepApp(dir string, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, err := loadAppMeta(dir)
	if err == nil {
		if m.Expired(now) {
			_ = os.RemoveAll(dir)
		}
		return
	}
	// No usable meta: an upload in progress or a failed one. Delete only once
	// nothing inside has been touched for a while.
	if now.Sub(newestModTime(dir)) > orphanGrace {
		_ = os.RemoveAll(dir)
	}
}

func newestModTime(dir string) time.Time {
	var newest time.Time
	if info, err := os.Stat(dir); err == nil {
		newest = info.ModTime()
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// spoolBody streams body into a temp file in dir, failing with errTooLarge
// once it exceeds max bytes.
func spoolBody(dir string, body io.Reader, max int64, pattern string) (string, int64, error) {
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(tmp, io.LimitReader(body, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = errTooLarge
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", 0, err
	}
	return tmp.Name(), n, nil
}

// ingest spools a bundle body into dir and extracts it into a fresh staging
// directory, which it returns. The caller installs it with commitFiles, or
// removes it on error. Enforces maxBytes on both the upload and the extracted
// total, and maxBundleFiles on the file count.
func (a *AppStore) ingest(dir string, body io.Reader, maxBytes int64) (string, int64, int, error) {
	spool, _, err := spoolBody(dir, body, maxBytes, ".bundle-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.Remove(spool)

	f, err := os.Open(spool)
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, 0, err
	}
	isZip, err := detectBundle(f)
	if err != nil {
		return "", 0, 0, err
	}
	staging, err := os.MkdirTemp(dir, ".extract-")
	if err != nil {
		return "", 0, 0, err
	}
	count, size, err := extractBundle(f, info.Size(), isZip, staging, maxBytes)
	if err != nil {
		_ = os.RemoveAll(staging)
		return "", 0, 0, err
	}
	return staging, size, count, nil
}

// commitFiles swaps staging in as the app's files/ directory. kv/ and meta are
// siblings and are untouched.
func commitFiles(dir, staging string) error {
	files := filepath.Join(dir, appFilesDir)
	old := filepath.Join(dir, appFilesDir+".old")
	_ = os.RemoveAll(old)
	hadOld := true
	if err := os.Rename(files, old); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		hadOld = false
	}
	if err := os.Rename(staging, files); err != nil {
		if hadOld {
			_ = os.Rename(old, files)
		}
		return err
	}
	if hadOld {
		_ = os.RemoveAll(old)
	}
	return nil
}

func detectBundle(f *os.File) (bool, error) {
	var magic [4]byte
	n, _ := f.ReadAt(magic[:], 0)
	switch {
	case n >= 4 && magic[0] == 'P' && magic[1] == 'K':
		return true, nil
	case n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return false, nil
	}
	return false, fmt.Errorf("%w: want a zip or tar.gz archive", errBundle)
}

type entryKind int

const (
	entryFile entryKind = iota
	entryDir
	entryOther // symlink, hardlink, device, fifo, ...
)

type bundleEntry struct {
	name string
	kind entryKind
	size int64
	body io.Reader // entryFile only; valid during the callback
}

// walkBundle calls fn for every entry in archive order. Archive read errors
// are reported as errBundle; errors returned by fn are passed through.
func walkBundle(f *os.File, size int64, isZip bool, fn func(bundleEntry) error) error {
	if isZip {
		zr, err := zip.NewReader(f, size)
		if err != nil {
			return fmt.Errorf("%w: %v", errBundle, err)
		}
		for _, zf := range zr.File {
			e := bundleEntry{name: zf.Name, size: int64(zf.UncompressedSize64), kind: zipKind(zf.Mode())}
			if e.kind != entryFile {
				if err := fn(e); err != nil {
					return err
				}
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				return fmt.Errorf("%w: %v", errBundle, err)
			}
			e.body = rc
			err = fn(e)
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%w: %v", errBundle, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errBundle, err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		e := bundleEntry{name: hdr.Name, size: hdr.Size}
		switch hdr.Typeflag {
		case tar.TypeReg:
			e.kind = entryFile
			e.body = tr
		case tar.TypeDir:
			e.kind = entryDir
		default:
			e.kind = entryOther
		}
		if err := fn(e); err != nil {
			return err
		}
	}
}

func zipKind(m fs.FileMode) entryKind {
	switch {
	case m.IsDir():
		return entryDir
	case m.IsRegular():
		return entryFile
	}
	return entryOther
}

// appPathSegments splits a client-supplied relative path into clean segments.
// It rejects backslashes, NULs, absolute paths and ".." but drops "" and ".".
func appPathSegments(p string) ([]string, error) {
	if strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return nil, errors.New("invalid path")
	}
	var segs []string
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "..":
			return nil, errors.New("invalid path")
		case "", ".":
		default:
			segs = append(segs, s)
		}
	}
	return segs, nil
}

// hiddenSegments reports whether a path is a dotfile, dot-dir or macOS
// metadata, which bundles skip and single-file writes refuse.
func hiddenSegments(segs []string) bool {
	for _, s := range segs {
		if strings.HasPrefix(s, ".") || s == "__MACOSX" {
			return true
		}
	}
	return false
}

type bundleItem struct {
	index int // position in the archive, to align the two passes
	segs  []string
	dir   bool
}

// extractBundle validates the archive in one pass (paths, entry types, count,
// declared size) and extracts it in a second pass with a hard byte budget,
// since declared sizes cannot be trusted. Returns the final file count and
// total size of dst.
func extractBundle(f *os.File, size int64, isZip bool, dst string, maxBytes int64) (int, int64, error) {
	var items []bundleItem
	var declared int64
	files := 0
	index := 0
	err := walkBundle(f, size, isZip, func(e bundleEntry) error {
		idx := index
		index++
		segs, err := appPathSegments(e.name)
		if err != nil {
			return fmt.Errorf("%w: unsafe path %q", errBundle, e.name)
		}
		if e.kind == entryOther {
			return fmt.Errorf("%w: %q is a link or special file (not allowed)", errBundle, e.name)
		}
		if len(segs) == 0 || hiddenSegments(segs) {
			return nil
		}
		if e.kind == entryFile {
			if e.size < 0 {
				return fmt.Errorf("%w: negative size for %q", errBundle, e.name)
			}
			files++
			if files > maxBundleFiles {
				return fmt.Errorf("%w: more than %d files", errBundle, maxBundleFiles)
			}
			declared += e.size
			if declared > maxBytes {
				return errTooLarge
			}
		}
		items = append(items, bundleItem{index: idx, segs: segs, dir: e.kind == entryDir})
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if files == 0 {
		return 0, 0, fmt.Errorf("%w: no files", errBundle)
	}
	items = stripTopDir(items)
	if err := checkBundleShape(items); err != nil {
		return 0, 0, err
	}

	budget := maxBytes
	cursor := 0
	index = 0
	err = walkBundle(f, size, isZip, func(e bundleEntry) error {
		idx := index
		index++
		if cursor >= len(items) || items[cursor].index != idx {
			return nil
		}
		it := items[cursor]
		cursor++
		if len(it.segs) == 0 {
			return nil
		}
		p := filepath.Join(append([]string{dst}, it.segs...)...)
		if it.dir {
			return os.MkdirAll(p, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		err = copyCounted(out, e.body, &budget)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return scanFiles(dst)
}

// stripTopDir drops a single shared top-level directory (e.g. "app/index.html"
// -> "index.html") when every entry lives under it.
func stripTopDir(items []bundleItem) []bundleItem {
	top := items[0].segs[0]
	for _, it := range items {
		if it.segs[0] != top || (len(it.segs) == 1 && !it.dir) {
			return items
		}
	}
	for i := range items {
		items[i].segs = items[i].segs[1:]
	}
	return items
}

// checkBundleShape rejects archives that use one path as both file and
// directory, which would otherwise fail mid-extraction.
func checkBundleShape(items []bundleItem) error {
	kinds := map[string]bool{}
	for _, it := range items {
		for i := 1; i <= len(it.segs); i++ {
			p := strings.Join(it.segs[:i], "/")
			isDir := i < len(it.segs) || it.dir
			if prev, ok := kinds[p]; ok && prev != isDir {
				return fmt.Errorf("%w: %q is both a file and a directory", errBundle, p)
			}
			kinds[p] = isDir
		}
	}
	return nil
}

// copyCounted copies src to dst, charging every byte against budget. Exceeding
// the budget returns errTooLarge; read failures are archive errors.
func copyCounted(dst io.Writer, src io.Reader, budget *int64) error {
	buf := make([]byte, 32<<10)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if int64(n) > *budget {
				return errTooLarge
			}
			*budget -= int64(n)
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return fmt.Errorf("%w: %v", errBundle, rerr)
		}
	}
}

// scanFiles counts regular files under root and sums their sizes.
func scanFiles(root string) (int, int64, error) {
	count := 0
	var size int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			count++
			size += info.Size()
		}
		return nil
	})
	return count, size, err
}

// resolveAppPath walks segs under root with Lstat at every step. Symlinks and
// paths through non-directories report fs.ErrNotExist, so nothing outside the
// app's files/ tree is reachable.
func resolveAppPath(root string, segs []string) (string, fs.FileInfo, error) {
	p := root
	info, err := os.Lstat(p)
	if err != nil {
		return "", nil, err
	}
	for _, s := range segs {
		if !info.IsDir() {
			return "", nil, fs.ErrNotExist
		}
		p = filepath.Join(p, s)
		info, err = os.Lstat(p)
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", nil, fs.ErrNotExist
		}
	}
	return p, info, nil
}

func writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, "upload too large")
	case errors.Is(err, errBundle):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("app store: %v", err)
		writeErr(w, http.StatusInternalServerError, "could not store upload")
	}
}

type appResponse struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
	FileCount int       `json:"file_count"`
	Size      int64     `json:"size"`
}

func (s *Server) appResponseFor(r *http.Request, tenant string, m *AppMeta) appResponse {
	return appResponse{
		ID:        m.ID,
		URL:       s.publicBase(r) + tenantPrefix(tenant) + "/a/" + m.ID + "/",
		ExpiresAt: m.ExpiresAt.UTC(),
		FileCount: m.FileCount,
		Size:      m.Size,
	}
}

// appFor resolves {tenant}/{id} from the path. Unknown tenants, invalid or
// missing apps and expired apps all 404; expired apps are removed on the way.
func (s *Server) appFor(w http.ResponseWriter, r *http.Request) (tenant, id, dir string, m *AppMeta, ok bool) {
	tenant = r.PathValue("tenant")
	if _, found := s.tenants.Get(tenant); !found {
		writeErr(w, http.StatusNotFound, "unknown tenant")
		return "", "", "", nil, false
	}
	id = r.PathValue("id")
	m, err := s.apps.load(tenant, id)
	if errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "app not found")
		return "", "", "", nil, false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read app")
		return "", "", "", nil, false
	}
	dir = s.apps.appDir(tenant, id)
	if m.Expired(time.Now()) {
		_ = os.RemoveAll(dir)
		writeErr(w, http.StatusNotFound, "app expired")
		return "", "", "", nil, false
	}
	return tenant, id, dir, m, true
}

// handleCreateApp: PUT /t/{tenant}/apps  (zip or tar.gz body)
func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	defTTL, maxTTL, maxBytes := t.effectiveLimits(s.cfg)

	id, dir, err := s.apps.create(t.Name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not allocate storage")
		return
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(dir)
		}
	}()

	staging, size, count, err := s.apps.ingest(dir, r.Body, maxBytes)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if err := commitFiles(dir, staging); err != nil {
		_ = os.RemoveAll(staging)
		writeStoreErr(w, err)
		return
	}

	now := time.Now()
	ttl := resolveTTL(r.URL.Query().Get("ttl"), defTTL, maxTTL)
	m := &AppMeta{
		ID:        id,
		Uploader:  uploader(r),
		CreatedAt: now,
		UpdatedAt: now,
		ExpiresAt: now.Add(ttl),
		FileCount: count,
		Size:      size,
	}
	if err := saveAppMeta(dir, m); err != nil {
		writeStoreErr(w, err)
		return
	}
	installed = true
	log.Printf("app %s/%s created (%d files, %d bytes, ttl %s) by %q", t.Name, id, count, size, ttl, uploader(r))
	writeJSON(w, http.StatusCreated, s.appResponseFor(r, t.Name, m))
}

// handleListApps: GET /t/{tenant}/apps
func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	list, err := s.apps.List(t.Name, time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not list apps")
		return
	}
	out := make([]appResponse, 0, len(list))
	for _, m := range list {
		out = append(out, s.appResponseFor(r, t.Name, m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}

// handleReplaceApp: PUT /t/{tenant}/apps/{id}  (zip or tar.gz body)
// Keeps the app's expiry unless ?ttl= is given.
func (s *Server) handleReplaceApp(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	defTTL, maxTTL, maxBytes := t.effectiveLimits(s.cfg)
	if _, _, _, _, ok := s.appFor(w, r); !ok {
		return
	}

	// Extract outside the lock; only the swap and meta write need it.
	staging, size, count, err := s.apps.ingest(s.apps.appDir(t.Name, r.PathValue("id")), r.Body, maxBytes)
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	tenant, id, dir, m, ok := s.appFor(w, r)
	if !ok {
		_ = os.RemoveAll(staging)
		return
	}
	if err := commitFiles(dir, staging); err != nil {
		_ = os.RemoveAll(staging)
		writeStoreErr(w, err)
		return
	}
	now := time.Now()
	m.FileCount, m.Size, m.UpdatedAt, m.UpdatedBy = count, size, now, uploader(r)
	if ttl := r.URL.Query().Get("ttl"); ttl != "" {
		m.ExpiresAt = now.Add(resolveTTL(ttl, defTTL, maxTTL))
	}
	if err := saveAppMeta(dir, m); err != nil {
		writeStoreErr(w, err)
		return
	}
	log.Printf("app %s/%s replaced (%d files, %d bytes) by %q", tenant, id, count, size, uploader(r))
	writeJSON(w, http.StatusOK, s.appResponseFor(r, tenant, m))
}

// handleDeleteApp: DELETE /t/{tenant}/apps/{id}
func (s *Server) handleDeleteApp(w http.ResponseWriter, r *http.Request) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	_, id, dir, _, ok := s.appFor(w, r)
	if !ok {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not delete app")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

// handlePutAppFile: PUT /t/{tenant}/apps/{id}/files/{path...}  (raw body)
// Writes via a temp file in the app dir and renames, so readers never see a
// partial file.
func (s *Server) handlePutAppFile(w http.ResponseWriter, r *http.Request) {
	t := requestTenant(r)
	_, _, dir, _, ok := s.appFor(w, r)
	if !ok {
		return
	}
	segs, err := appPathSegments(r.PathValue("path"))
	if err != nil || len(segs) == 0 || hiddenSegments(segs) {
		writeErr(w, http.StatusBadRequest, "invalid file path")
		return
	}
	_, _, maxBytes := t.effectiveLimits(s.cfg)
	spool, size, err := spoolBody(dir, r.Body, maxBytes, ".put-*")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	defer os.Remove(spool)

	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	tenant, id, dir, m, ok := s.appFor(w, r)
	if !ok {
		return
	}
	filesDir := filepath.Join(dir, appFilesDir)
	var oldSize int64
	exists := false
	if _, info, err := resolveAppPath(filesDir, segs); err == nil {
		if info.IsDir() {
			writeErr(w, http.StatusBadRequest, "path is a directory")
			return
		}
		exists, oldSize = true, info.Size()
	} else if !errors.Is(err, fs.ErrNotExist) {
		writeStoreErr(w, err)
		return
	}

	count, total, err := scanFiles(filesDir)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	newTotal := total - oldSize + size
	if newTotal > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "upload too large: app would exceed its size limit")
		return
	}
	if !exists {
		count++
		if count > maxBundleFiles {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("app would exceed %d files", maxBundleFiles))
			return
		}
	}

	target := filepath.Join(append([]string{filesDir}, segs...)...)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid file path")
		return
	}
	if err := os.Rename(spool, target); err != nil {
		writeStoreErr(w, err)
		return
	}

	m.FileCount, m.Size, m.UpdatedAt, m.UpdatedBy = count, newTotal, time.Now(), uploader(r)
	if err := saveAppMeta(dir, m); err != nil {
		writeStoreErr(w, err)
		return
	}
	log.Printf("app %s/%s file %s written (%d bytes) by %q", tenant, id, strings.Join(segs, "/"), size, uploader(r))
	writeJSON(w, http.StatusOK, s.appResponseFor(r, tenant, m))
}

// handleDeleteAppFile: DELETE /t/{tenant}/apps/{id}/files/{path...}
func (s *Server) handleDeleteAppFile(w http.ResponseWriter, r *http.Request) {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	tenant, id, dir, m, ok := s.appFor(w, r)
	if !ok {
		return
	}
	segs, err := appPathSegments(r.PathValue("path"))
	if err != nil || len(segs) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid file path")
		return
	}
	filesDir := filepath.Join(dir, appFilesDir)
	target, info, err := resolveAppPath(filesDir, segs)
	if err != nil || !info.Mode().IsRegular() {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	if err := os.Remove(target); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not delete file")
		return
	}
	count, total, err := scanFiles(filesDir)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	m.FileCount, m.Size, m.UpdatedAt, m.UpdatedBy = count, total, time.Now(), uploader(r)
	if err := saveAppMeta(dir, m); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": strings.Join(segs, "/"), "app": id, "tenant": tenant})
}

// handleAppRedirect: /t/{tenant}/a/{id} -> /t/{tenant}/a/{id}/ so relative
// URLs inside the app resolve.
func (s *Server) handleAppRedirect(w http.ResponseWriter, r *http.Request) {
	if _, _, _, _, ok := s.appFor(w, r); !ok {
		return
	}
	target := r.URL.EscapedPath() + "/"
	if q := r.URL.RawQuery; q != "" {
		target += "?" + q
	}
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

// handleAppServe: /t/{tenant}/a/{id}/{path...}  (public, no auth)
// api/... is routed to the function runner; everything else is static.
func (s *Server) handleAppServe(w http.ResponseWriter, r *http.Request) {
	tenant, id, dir, _, ok := s.appFor(w, r)
	if !ok {
		return
	}
	segs, err := appPathSegments(r.PathValue("path"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if len(segs) > 0 && segs[0] == "api" {
		s.serveAppFunction(w, r, tenant, id, dir, segs[1:])
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.serveAppStatic(w, r, dir, segs)
}

func (s *Server) serveAppStatic(w http.ResponseWriter, r *http.Request, dir string, segs []string) {
	filesDir := filepath.Join(dir, appFilesDir)
	p, info, err := resolveAppPath(filesDir, segs)
	if err == nil && info.IsDir() {
		p, info, err = resolveAppPath(filesDir, append(append([]string{}, segs...), "index.html"))
	}
	if err != nil || !info.Mode().IsRegular() {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	defer f.Close()

	head := make([]byte, appSniffLen)
	n, _ := io.ReadFull(f, head)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not read file")
		return
	}

	w.Header().Set("Content-Type", contentTypeFor(info.Name(), head[:n]))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// serveAppFunction resolves api/<rel> to files/api/<rel>.js or
// files/api/<rel>/index.js and hands the request to the function runner.
// Source is never served as a static file.
func (s *Server) serveAppFunction(w http.ResponseWriter, r *http.Request, tenant, id, dir string, rel []string) {
	if s.functions == nil {
		writeErr(w, http.StatusServiceUnavailable, "functions disabled")
		return
	}
	var candidates [][]string
	if len(rel) == 0 {
		candidates = [][]string{{"api", "index.js"}}
	} else {
		last := rel[len(rel)-1]
		candidates = [][]string{
			append(append([]string{"api"}, rel[:len(rel)-1]...), last+".js"),
			append(append([]string{"api"}, rel...), "index.js"),
		}
	}

	filesDir := filepath.Join(dir, appFilesDir)
	var fnSegs []string
	var info fs.FileInfo
	for _, c := range candidates {
		if _, fi, err := resolveAppPath(filesDir, c); err == nil && fi.Mode().IsRegular() {
			fnSegs, info = c, fi
			break
		}
	}
	if info == nil {
		writeErr(w, http.StatusNotFound, "function not found")
		return
	}

	req := r.Clone(r.Context())
	for k := range req.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-hoard-") {
			delete(req.Header, k)
		}
	}
	s.functions.ServeFunction(w, req, FunctionCall{
		Tenant:    tenant,
		AppID:     id,
		Script:    path.Join(append([]string{tenant, id, appFilesDir}, fnSegs...)...),
		Version:   fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size()),
		PublicURL: s.publicBase(r) + r.URL.RequestURI(),
	})
}
