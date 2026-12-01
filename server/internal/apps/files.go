package apps

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Layout under DATA_DIR/apps:
//
//	<app_id>/deploys/<deploy_id>/...   immutable file tree of one deployment
//	<app_id>/deploys/.staging-<id>/    being built; renamed into place when done
//	<app_id>/entries/<deploy_id>/      generated function entry shims
//	<app_id>/tmp/                      upload spools
//
// A deployment never changes once it has a row: single-file edits build a
// new tree from hardlinks of the old one plus the change, so readers never see
// a half-written file and rollback is a pointer swap.
type Layout struct{ Root string }

func (l Layout) AppDir(appID string) string { return filepath.Join(l.Root, appID) }
func (l Layout) DeployDir(appID, deployID string) string {
	return filepath.Join(l.Root, appID, "deploys", deployID)
}
func (l Layout) EntriesDir(appID, deployID string) string {
	return filepath.Join(l.Root, appID, "entries", deployID)
}
func (l Layout) stagingDir(appID, deployID string) string {
	return filepath.Join(l.Root, appID, "deploys", ".staging-"+deployID)
}
func (l Layout) tmpDir(appID string) string { return filepath.Join(l.Root, appID, "tmp") }

// Resolve walks segs under root with Lstat at every step. Symlinks and paths
// through non-directories report fs.ErrNotExist, so nothing outside the
// deployment tree is reachable even if a link somehow got in.
func Resolve(root string, segs []string) (string, fs.FileInfo, error) {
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

// cloneTree recreates src under dst with hardlinked regular files (copies if
// the filesystem refuses links). Only directories and regular files exist in a
// deployment, so anything else is skipped.
func cloneTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			if err := os.Link(p, target); err == nil {
				return nil
			}
			return copyFile(p, target)
		}
		return nil
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// FileEntry is one file of a deployment, for listings.
type FileEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ListFiles returns every regular file of a deployment tree, sorted.
func ListFiles(root string) ([]FileEntry, error) {
	out := []FileEntry{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, FileEntry{Path: filepath.ToSlash(rel), Size: info.Size()})
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	return out, err
}

// knownTypes covers common types without relying on /etc/mime.types, which is
// absent in distroless images.
var knownTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".htm":         "text/html; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".map":         "application/json",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".txt":         "text/plain; charset=utf-8",
	".md":          "text/markdown; charset=utf-8",
	".csv":         "text/csv; charset=utf-8",
	".xml":         "text/xml; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".avif":        "image/avif",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".wasm":        "application/wasm",
	".pdf":         "application/pdf",
	".mp4":         "video/mp4",
	".webm":        "video/webm",
	".mp3":         "audio/mpeg",
	".ogg":         "audio/ogg",
	".wav":         "audio/wav",
	".zip":         "application/zip",
}

// ContentType resolves a Content-Type from the extension, Go's mime table,
// then sniffing, defaulting to a binary type.
func ContentType(name string, head []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := knownTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	if len(head) > 0 {
		return http.DetectContentType(head)
	}
	return "application/octet-stream"
}
