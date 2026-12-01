package edge

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// ErrUnavailable means this build cannot run functions on this platform.
var ErrUnavailable = errors.New("edge-runtime unavailable")

// errSandboxRequired: launch refused to start the runtime unconfined.
var errSandboxRequired = errors.New("network sandbox required")

var (
	extractOnce sync.Once
	extracted   string
	extractErr  error
)

// binaryPath returns the edge-runtime executable: the override if set, else
// the embedded copy extracted under dataDir/runtime/<sha>/ (once per binary
// version; later starts reuse it).
func binaryPath(override, dataDir string) (string, error) {
	if override != "" {
		info, err := os.Stat(override)
		if err != nil {
			return "", fmt.Errorf("EDGE_RUNTIME_BIN: %w", err)
		}
		if info.IsDir() || info.Mode()&0o111 == 0 {
			return "", fmt.Errorf("EDGE_RUNTIME_BIN %s is not an executable file", override)
		}
		return override, nil
	}
	if len(embeddedZst) == 0 {
		if runtime.GOOS != "linux" {
			// edge-runtime has had no non-Linux release since v1.74.3.
			return "", fmt.Errorf("%w: functions need Linux (edge-runtime ships no %s build); run hoard on Linux or in Docker. Static files and the panels work here",
				ErrUnavailable, runtime.GOOS)
		}
		return "", fmt.Errorf("%w: this hoard build has no embedded edge-runtime for %s/%s; use a release binary or the Docker image, or set EDGE_RUNTIME_BIN to an edge-runtime v1.80 binary",
			ErrUnavailable, runtime.GOOS, runtime.GOARCH)
	}
	extractOnce.Do(func() { extracted, extractErr = extract(dataDir) })
	return extracted, extractErr
}

func extract(dataDir string) (string, error) {
	sum := sha256.Sum256(embeddedZst)
	dir := filepath.Join(dataDir, "runtime", hex.EncodeToString(sum[:8]))
	bin := filepath.Join(dir, "edge-runtime")
	if info, err := os.Stat(bin); err == nil && info.Mode().IsRegular() {
		return bin, nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".edge-runtime-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if err := decompress(tmp, embeddedZst); err != nil {
		tmp.Close()
		return "", fmt.Errorf("decompress edge-runtime: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	// Rename is atomic, so concurrent starts on one data dir are safe.
	if err := os.Rename(tmp.Name(), bin); err != nil {
		return "", err
	}
	pruneOldRuntimes(filepath.Join(dataDir, "runtime"), filepath.Base(dir))
	return bin, nil
}

// pruneOldRuntimes removes runtime dirs left by earlier hoard versions.
func pruneOldRuntimes(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != keep && len(e.Name()) == 16 && isHex(e.Name()) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}
