package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"hoard.sharath.page/server/internal/apps"
)

// WalkDir lists an app directory without following symlinks. Hidden
// directories are reported but not descended into (the server drops them).
func WalkDir(root string) ([]Entry, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	var out []Entry
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		hidden := strings.HasPrefix(d.Name(), ".") || d.Name() == "__MACOSX"
		t := d.Type()
		switch {
		case t&fs.ModeSymlink != 0:
			if hidden {
				out = append(out, Entry{Path: rel, Kind: KindFile})
				return nil
			}
			out = append(out, Entry{Path: rel, Kind: KindLink})
		case d.IsDir():
			out = append(out, Entry{Path: rel, Kind: KindDir})
			if hidden {
				return filepath.SkipDir
			}
		case t.IsRegular():
			fi, err := d.Info()
			if err != nil {
				return err
			}
			abs := p
			out = append(out, Entry{Path: rel, Kind: KindFile, Size: fi.Size(), Read: func() ([]byte, error) { return os.ReadFile(abs) }})
		default:
			out = append(out, Entry{Path: rel, Kind: KindSpecial})
		}
		return nil
	})
	return out, err
}

// ReadArchive lists a zip or tar.gz bundle the way the server reads it.
func ReadArchive(b []byte) ([]Entry, error) {
	switch {
	case len(b) >= 4 && b[0] == 'P' && b[1] == 'K':
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, fmt.Errorf("not a readable zip: %w", err)
		}
		var out []Entry
		for _, f := range zr.File {
			e := Entry{Path: f.Name, Size: int64(f.UncompressedSize64)}
			switch m := f.Mode(); {
			case m.IsDir():
				e.Kind = KindDir
			case m.IsRegular():
				zf := f
				e.Read = func() ([]byte, error) {
					rc, err := zf.Open()
					if err != nil {
						return nil, err
					}
					defer rc.Close()
					return io.ReadAll(io.LimitReader(rc, apps.MaxExtractBytes))
				}
			case m&fs.ModeSymlink != 0:
				e.Kind = KindLink
			default:
				e.Kind = KindSpecial
			}
			out = append(out, e)
		}
		return out, nil
	case len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b:
		gz, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("not a readable tar.gz: %w", err)
		}
		tr := tar.NewReader(gz)
		var out []Entry
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			if err != nil {
				return nil, fmt.Errorf("not a readable tar.gz: %w", err)
			}
			e := Entry{Path: h.Name, Size: h.Size}
			switch h.Typeflag {
			case tar.TypeXGlobalHeader:
				continue
			case tar.TypeReg:
				data, err := io.ReadAll(io.LimitReader(tr, apps.MaxExtractBytes))
				if err != nil {
					return nil, fmt.Errorf("not a readable tar.gz: %w", err)
				}
				e.Read = func() ([]byte, error) { return data, nil }
			case tar.TypeDir:
				e.Kind = KindDir
			case tar.TypeSymlink, tar.TypeLink:
				e.Kind = KindLink
			default:
				e.Kind = KindSpecial
			}
			out = append(out, e)
		}
	}
	return nil, errors.New("not a zip or tar.gz archive")
}

// Pack writes the entries the server keeps (r.live) as a tar.gz, in their
// original paths so the server's top-directory stripping sees what the
// validator saw.
func Pack(r *Report) ([]byte, error) {
	live := append([]Entry(nil), r.live...)
	sort.Slice(live, func(i, j int) bool { return live[i].Path < live[j].Path })
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	for _, e := range live {
		if e.Kind == KindDir {
			if err := tw.WriteHeader(&tar.Header{Name: e.Path + "/", Typeflag: tar.TypeDir, Mode: 0o755, Format: tar.FormatPAX}); err != nil {
				return nil, err
			}
			continue
		}
		data, err := e.Read()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", e.Path, err)
		}
		h := &tar.Header{Name: e.Path, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data)), Format: tar.FormatPAX}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var nodeLineRE = regexp.MustCompile(`:(\d+)\s*\n`)

// NodeSyntax returns a checker that runs `node --check` on each module, or
// nil when node isn't on PATH (the server then reports syntax errors as a
// boot_error on the function's first request).
func NodeSyntax() SyntaxChecker {
	node, err := exec.LookPath("node")
	if err != nil {
		return nil
	}
	return func(p string, src []byte) error {
		dir, err := os.MkdirTemp("", "hoard-check-")
		if err != nil {
			return nil
		}
		defer os.RemoveAll(dir)
		f := filepath.Join(dir, "fn.mjs")
		if err := os.WriteFile(f, src, 0o600); err != nil {
			return nil
		}
		out, err := exec.Command(node, "--check", f).CombinedOutput()
		if err == nil {
			return nil
		}
		msg := string(out)
		line := ""
		if m := nodeLineRE.FindStringSubmatch(msg); m != nil {
			line = " at line " + m[1]
		}
		for _, l := range strings.Split(msg, "\n") {
			if strings.HasPrefix(l, "SyntaxError") {
				return fmt.Errorf("syntax error%s: %s", line, l)
			}
		}
		return fmt.Errorf("syntax error%s", line)
	}
}
