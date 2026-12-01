package apps

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Bundle limits. The upload cap matches Cloudflare's 100 MB request body limit
// on Free/Pro plans, so deploys behave the same behind a tunnel.
const (
	MaxUploadBytes  = 100 << 20
	MaxExtractBytes = 256 << 20
	MaxFiles        = 5000
)

var (
	// ErrBundle marks a malformed or unsafe archive; the message is user-safe.
	ErrBundle = errors.New("invalid bundle")
	// ErrTooLarge marks an upload or extracted tree over its byte budget.
	ErrTooLarge = errors.New("too large")
)

// spool streams body into a new temp file in dir, failing with ErrTooLarge
// once it exceeds max bytes. The caller removes the returned file.
func spool(dir string, body io.Reader, max int64, pattern string) (string, int64, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(tmp, io.LimitReader(body, max+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = ErrTooLarge
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		err = ErrTooLarge
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", 0, err
	}
	return tmp.Name(), n, nil
}

// extractArchive validates and unpacks a zip or tar.gz at archivePath into
// the empty directory dst. It returns the file count and total size.
func extractArchive(archivePath, dst string, maxBytes int64, maxFiles int) (int, int64, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	isZip, err := detectBundle(f)
	if err != nil {
		return 0, 0, err
	}
	return extractBundle(f, info.Size(), isZip, dst, maxBytes, maxFiles)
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
	return false, fmt.Errorf("%w: want a zip or tar.gz archive", ErrBundle)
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
// are reported as ErrBundle; errors returned by fn pass through.
func walkBundle(f *os.File, size int64, isZip bool, fn func(bundleEntry) error) error {
	if isZip {
		zr, err := zip.NewReader(f, size)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBundle, err)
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
				return fmt.Errorf("%w: %v", ErrBundle, err)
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
		return fmt.Errorf("%w: %v", ErrBundle, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBundle, err)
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

// PathSegments splits a client-supplied relative path into clean segments.
// It rejects backslashes, NULs, absolute paths and ".." but drops "" and ".".
func PathSegments(p string) ([]string, error) {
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

// Hidden reports whether a path is a dotfile, dot-dir or macOS metadata,
// which bundles skip, single-file writes refuse and static serving hides.
func Hidden(segs []string) bool {
	for _, s := range segs {
		if strings.HasPrefix(s, ".") || s == "__MACOSX" {
			return true
		}
	}
	return false
}

// ManifestFile is the app manifest at the bundle root (connector bindings
// and other per-app settings). It deploys like any file but is never served.
const ManifestFile = "hoard.json"

// Private reports whether static serving must hide a path: Hidden paths and
// the root manifest.
func Private(segs []string) bool {
	return Hidden(segs) || (len(segs) == 1 && segs[0] == ManifestFile)
}

type bundleItem struct {
	index int // position in the archive, to align the two passes
	segs  []string
	dir   bool
}

// extractBundle validates the archive in one pass (paths, entry types, count,
// declared size) and extracts it in a second pass with a hard byte budget,
// since declared sizes cannot be trusted.
func extractBundle(f *os.File, size int64, isZip bool, dst string, maxBytes int64, maxFiles int) (int, int64, error) {
	var items []bundleItem
	var declared int64
	files := 0
	index := 0
	err := walkBundle(f, size, isZip, func(e bundleEntry) error {
		idx := index
		index++
		segs, err := PathSegments(e.name)
		if err != nil {
			return fmt.Errorf("%w: unsafe path %q", ErrBundle, e.name)
		}
		if e.kind == entryOther {
			return fmt.Errorf("%w: %q is a link or special file (not allowed)", ErrBundle, e.name)
		}
		if len(segs) == 0 || Hidden(segs) {
			return nil
		}
		if e.kind == entryFile {
			if e.size < 0 {
				return fmt.Errorf("%w: negative size for %q", ErrBundle, e.name)
			}
			files++
			if files > maxFiles {
				return fmt.Errorf("%w: more than %d files", ErrBundle, maxFiles)
			}
			declared += e.size
			if declared > maxBytes {
				return ErrTooLarge
			}
		}
		items = append(items, bundleItem{index: idx, segs: segs, dir: e.kind == entryDir})
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if files == 0 {
		return 0, 0, fmt.Errorf("%w: no files", ErrBundle)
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
// -> "index.html") when every entry lives under it, unless that directory
// means something at the app root: a bundle holding only api/ is an API-only
// app, not a wrapper folder.
func stripTopDir(items []bundleItem) []bundleItem {
	top := items[0].segs[0]
	if ReservedTopDir(top) {
		return items
	}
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

// ReservedTopDir reports whether a single shared top-level directory must be
// kept rather than stripped as a wrapper. The CLI validator and
// skills/hoard-app/validate.mjs apply the same rule.
func ReservedTopDir(name string) bool { return name == FunctionsDir }

// checkBundleShape rejects archives that use one path as both file and
// directory, which would otherwise fail mid-extraction.
func checkBundleShape(items []bundleItem) error {
	kinds := map[string]bool{}
	for _, it := range items {
		for i := 1; i <= len(it.segs); i++ {
			p := strings.Join(it.segs[:i], "/")
			isDir := i < len(it.segs) || it.dir
			if prev, ok := kinds[p]; ok && prev != isDir {
				return fmt.Errorf("%w: %q is both a file and a directory", ErrBundle, p)
			}
			kinds[p] = isDir
		}
	}
	return nil
}

// copyCounted copies src to dst, charging every byte against budget.
func copyCounted(dst io.Writer, src io.Reader, budget *int64) error {
	buf := make([]byte, 32<<10)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if int64(n) > *budget {
				return ErrTooLarge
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
			return fmt.Errorf("%w: %v", ErrBundle, rerr)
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
