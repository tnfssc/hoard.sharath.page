// Package edge runs tenant functions in Supabase edge-runtime (V8 isolates
// with per-request CPU and memory limits). Go extracts the embedded runtime on
// first use, starts it as a supervised child behind a Landlock policy that
// only lets it connect to hoard's egress proxy, writes one entry module per
// (deployment, function) and proxies requests to the runtime's main service.
package edge

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed js
var jsFS embed.FS

const (
	startTimeout  = 30 * time.Second
	probeTimeout  = 2 * time.Second
	probeInterval = 10 * time.Second
	// WorkerLifetime caps a warm isolate's life so CPU totals (reported at
	// worker shutdown) land in usage regularly.
	WorkerLifetime = 5 * time.Minute
)

// Options configures the runtime.
type Options struct {
	DataDir string
	// Bin overrides the embedded edge-runtime binary.
	Bin string
	// ProxyAddr is the egress proxy (host:port on loopback). It is also the
	// only TCP destination the runtime process may connect to.
	ProxyAddr string
	// Secret authenticates Go to the main service and the event worker to Go.
	Secret string
	// MaxParallelism caps concurrent user workers (0 = runtime default).
	MaxParallelism int
	// RequireSandbox refuses to start the runtime when the Landlock network
	// policy can't be applied, instead of running it unconfined.
	RequireSandbox bool
}

// Limits apply to one invocation.
type Limits struct {
	CPUSoftMs int64 `json:"cpuSoftMs"`
	CPUHardMs int64 `json:"cpuHardMs"`
	MemoryMB  int64 `json:"memoryMb"`
	// WorkerTimeoutMs is the isolate's lifetime (it serves many requests).
	WorkerTimeoutMs int64 `json:"workerTimeoutMs"`
	// Wall bounds this request end to end (enforced by Go).
	Wall time.Duration `json:"-"`
}

// Call describes one function invocation.
type Call struct {
	OrgID, AppID, DeployID string
	AppDir                 string // DATA_DIR/apps/<app>
	DeployDir              string // DATA_DIR/apps/<app>/deploys/<deploy>
	EntriesDir             string // DATA_DIR/apps/<app>/entries/<deploy>
	Script                 []string
	PublicURL              string
	Ref                    string // egress attribution (projectRef)
	KVToken                string
	Limits                 Limits

	// ConnectorsToken authorizes env.CONNECTORS calls for this deployment.
	ConnectorsToken string
	// ViewerToken names the signed-in visitor for "as": "viewer" connector
	// bindings while this request runs. The shim hides it from user code.
	ViewerToken string

	// RequestID tags this invocation's console lines (function logs). Empty
	// when the app's logs are off. Functions see it as the Hoard-Request-Id
	// request header.
	RequestID string
}

type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	addr string
}

// Runtime supervises one edge-runtime process.
type Runtime struct {
	opts   Options
	client *http.Client

	mu        sync.Mutex
	cur       *process
	closed    bool
	jsDir     string
	lastStart time.Time
	failures  int
	stop      chan struct{}
	// sandboxLogged: the "sandbox required" refusal was logged (under mu).
	sandboxLogged bool

	entryMu  sync.Mutex
	prepared sync.Map // entries dirs written by this process
}

func New(opts Options) *Runtime {
	if opts.Secret == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		opts.Secret = hex.EncodeToString(b)
	}
	return &Runtime{
		opts: opts,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:               nil,
				DisableCompression:  true, // pass bodies through byte-for-byte
				MaxIdleConnsPerHost: 64,
				IdleConnTimeout:     30 * time.Second,
			},
			// A function's 3xx belongs to the visitor. Following it here would
			// fetch the target from hoard's own network, past the egress block.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		stop: make(chan struct{}),
	}
}

// Secret is the per-process secret shared with the JS services.
func (rt *Runtime) Secret() string { return rt.opts.Secret }

// Available reports whether a runtime binary can be found, without starting it.
func (rt *Runtime) Available() error {
	if rt.opts.Bin != "" || len(embeddedZst) > 0 {
		return nil
	}
	_, err := binaryPath(rt.opts.Bin, rt.opts.DataDir)
	return err
}

// Close kills the runtime.
func (rt *Runtime) Close() {
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	rt.closed = true
	close(rt.stop)
	cur := rt.cur
	rt.cur = nil
	rt.mu.Unlock()
	if cur != nil {
		cur.kill()
		select {
		case <-cur.done:
		case <-time.After(5 * time.Second):
		}
	}
	rt.client.CloseIdleConnections()
}

// writeJS copies the embedded main/event services into a content-addressed
// directory so a hoard upgrade never runs stale scripts.
func (rt *Runtime) writeJS() (string, error) {
	if rt.jsDir != "" {
		return rt.jsDir, nil
	}
	h := sha256.New()
	_ = fs.WalkDir(jsFS, "js", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := jsFS.ReadFile(p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return nil
	})
	dir := filepath.Join(rt.opts.DataDir, "runtime", "js-"+hex.EncodeToString(h.Sum(nil))[:12])
	err := fs.WalkDir(jsFS, "js", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := jsFS.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dir, strings.TrimPrefix(p, "js/"))
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o640)
	})
	if err != nil {
		return "", err
	}
	if err := writeStopMarkers(dir); err != nil {
		return "", err
	}
	rt.jsDir = dir
	return dir, nil
}

// writeStopMarkers puts empty deno.json and package.json in dir. Deno walks up
// from a module looking for workspace config and bundles everything near the
// nearest package.json (node_modules included) into the worker; without a
// stop, a DATA_DIR inside some project pulls that project's files into every
// isolate (and boots seconds slower).
func writeStopMarkers(dir string) error {
	for _, name := range []string{"deno.json", "package.json"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := writeAtomic(p, []byte("{}\n")); err != nil {
			return err
		}
	}
	return nil
}

// ensure returns a healthy process, starting one if needed. Holding mu
// across the start makes concurrent first calls wait for one process.
func (rt *Runtime) ensure() (*process, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return nil, errors.New("runtime closed")
	}
	if rt.cur != nil {
		select {
		case <-rt.cur.done:
			rt.cur = nil
		default:
			return rt.cur, nil
		}
	}
	// Back off after repeated crashes so a broken runtime doesn't spin.
	if rt.failures > 2 && time.Since(rt.lastStart) < time.Duration(min(rt.failures, 6))*5*time.Second {
		return nil, errors.New("function runtime is restarting after repeated failures")
	}
	p, err := rt.startLocked()
	rt.lastStart = time.Now()
	if err != nil {
		// A missing runtime or sandbox is a setup problem, not a crash: keep
		// its explanation instead of backing off into a generic error.
		if !errors.Is(err, ErrUnavailable) {
			rt.failures++
		}
		return nil, err
	}
	rt.cur = p
	return p, nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func (rt *Runtime) startLocked() (*process, error) {
	t0 := time.Now()
	bin, err := binaryPath(rt.opts.Bin, rt.opts.DataDir)
	if err != nil {
		return nil, err
	}
	tBin := time.Since(t0)
	js, err := rt.writeJS()
	if err != nil {
		return nil, fmt.Errorf("write runtime scripts: %w", err)
	}
	_, proxyPortStr, err := net.SplitHostPort(rt.opts.ProxyAddr)
	if err != nil {
		return nil, fmt.Errorf("proxy address: %w", err)
	}
	proxyPort, _ := strconv.Atoi(proxyPortStr)
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	home := filepath.Join(rt.opts.DataDir, "runtime", "home")
	if err := os.MkdirAll(home, 0o750); err != nil {
		return nil, err
	}
	args := []string{"start", "-i", "127.0.0.1", "-p", strconv.Itoa(port),
		"--main-service", filepath.Join(js, "main"),
		"--event-worker", filepath.Join(js, "events"),
		"--policy", "per_request",
		"--graceful-exit-timeout", "2",
		"--request-wait-timeout", "10000",
	}
	if rt.opts.MaxParallelism > 0 {
		args = append(args, "--max-parallelism", strconv.Itoa(rt.opts.MaxParallelism))
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = home
	proxyURL := "http://" + rt.opts.ProxyAddr
	cmd.Env = []string{
		"HOME=" + home,
		"DENO_DIR=" + filepath.Join(home, "deno"),
		"PATH=/usr/bin:/bin",
		"HTTP_PROXY=" + proxyURL, "HTTPS_PROXY=" + proxyURL,
		"http_proxy=" + proxyURL, "https_proxy=" + proxyURL,
		"NO_PROXY=", "no_proxy=",
		"HOARD_EDGE_SECRET=" + rt.opts.Secret,
		// The main service scrubs these from error messages.
		"HOARD_DATA_DIRS=" + dataDirs(rt.opts.DataDir),
		// Plain console output: function logs store text, not ANSI colors.
		"NO_COLOR=1",
	}
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	p, sbErr, err := launch(cmd, []uint16{uint16(proxyPort)}, rt.opts.RequireSandbox)
	if errors.Is(err, errSandboxRequired) {
		if !rt.sandboxLogged { // every function call retries; log once
			rt.sandboxLogged = true
			slog.Error("edge-runtime not started: the Landlock network sandbox is unavailable; set FN_SANDBOX=optional to run functions without it",
				"reason", sbErr)
		}
		return nil, fmt.Errorf("%w: the network sandbox for functions (Landlock, Linux 6.7+) is unavailable here (%v); the operator can set FN_SANDBOX=optional to run without it",
			ErrUnavailable, sbErr)
	}
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	p.addr = "127.0.0.1:" + strconv.Itoa(port)
	go logLines(stdout, slog.LevelDebug)
	go logLines(stderr, slog.LevelInfo)
	if sbErr != nil {
		slog.Warn("edge-runtime runs without the Landlock network sandbox (FN_SANDBOX=optional); functions could open raw sockets to private addresses",
			"reason", sbErr)
	}
	go rt.watch(p)

	deadline := time.Now().Add(startTimeout)
	for {
		select {
		case <-p.done:
			return nil, fmt.Errorf("edge-runtime exited during startup: %v", p.err)
		default:
		}
		if rt.probe(p.addr) == nil {
			slog.Info("edge-runtime ready", "pid", cmd.Process.Pid, "addr", p.addr, "landlock", sbErr == nil,
				"binary_ms", tBin.Milliseconds(), "total_ms", time.Since(t0).Milliseconds())
			rt.failures = 0
			return p, nil
		}
		if time.Now().After(deadline) {
			p.kill()
			return nil, errors.New("edge-runtime not ready before deadline")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// watch logs exits and kills a process that stops answering its health probe;
// the next call (or Prewarm) starts a fresh one.
func (rt *Runtime) watch(p *process) {
	t := time.NewTicker(probeInterval)
	defer t.Stop()
	misses := 0
	for {
		select {
		case <-p.done:
			slog.Warn("edge-runtime exited", "pid", p.cmd.Process.Pid, "err", p.err)
			rt.mu.Lock()
			if rt.cur == p {
				rt.cur = nil
				rt.failures++
			}
			closed := rt.closed
			rt.mu.Unlock()
			if !closed {
				// Restart eagerly so the next visitor doesn't pay the boot.
				time.AfterFunc(time.Second, func() { _, _ = rt.ensure() })
			}
			return
		case <-rt.stop:
			return
		case <-t.C:
			if err := rt.probe(p.addr); err != nil {
				misses++
				if misses >= 3 {
					slog.Warn("edge-runtime unresponsive, killing", "pid", p.cmd.Process.Pid, "err", err)
					p.kill()
				}
			} else {
				misses = 0
			}
		}
	}
}

func (rt *Runtime) probe(addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/_hoard/health", nil)
	res, err := rt.client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", res.Status)
	}
	return nil
}

func logLines(r io.Reader, level slog.Level) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		lv := level
		if strings.Contains(line, "panic") || strings.Contains(line, "fatal") {
			lv = slog.LevelWarn
		}
		slog.Log(context.Background(), lv, "edge-runtime", "line", line)
	}
}

// vfsRoot is where edge-runtime v1.80 mounts a worker's eszip while it runs:
// a module at <apps root>/<app>/x is evaluated as
// file:///var/tmp/sb-compile-edge-runtime/<app>/x (verified 2026-12-02, see
// .agents/notes/platform/fix-function-import-sandbox.md). Nothing on the host
// is read under it.
const vfsRoot = "/var/tmp/sb-compile-edge-runtime"

// deniedScheme is where the import map sends every file: URL outside the
// worker's own deployment and entries. The runtime refuses the unknown
// scheme, so the file is never read; the main service rewrites the error.
const deniedScheme = "hoard-denied:"

// sandbox is a call's directories with symlinks resolved, so the import map's
// prefixes match the URLs the runtime builds.
type sandbox struct {
	appDir, deployDir, entriesDir string
}

func resolveDirs(c Call) (sandbox, error) {
	app, err := realPath(c.AppDir)
	if err != nil {
		return sandbox{}, err
	}
	under := func(p string) (string, error) {
		rel, err := filepath.Rel(c.AppDir, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("%s is not under the app dir", p)
		}
		return filepath.Join(app, rel), nil
	}
	dep, err := under(c.DeployDir)
	if err != nil {
		return sandbox{}, err
	}
	ent, err := under(c.EntriesDir)
	if err != nil {
		return sandbox{}, err
	}
	return sandbox{appDir: app, deployDir: dep, entriesDir: ent}, nil
}

// realPath resolves symlinks in p, keeping any missing tail as is.
func realPath(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	r, err := filepath.EvalSymlinks(p)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(p) == p {
		return "", err
	}
	parent, err := realPath(filepath.Dir(p))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(p)), nil
}

func fileURL(dir string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(dir) + "/"}).String()
}

// importMap confines a worker's modules to its own deployment. edge-runtime
// builds the worker's module graph in the runtime process, which can read
// every app's files, and ignores the worker's allow_read while doing it; the
// only per-worker hook into resolution is the deno.json found next to the
// entry module. Longest prefix wins, so file:/// catches every path except
// the deployment and the entries dir (hoard's shims), in both their host form
// (graph building) and their VFS form (evaluation). Relative climbs, absolute
// paths and file: URLs are all URLs by the time the map applies, with ".."
// and "%2e%2e" already normalized away.
func importMap(s sandbox) []byte {
	vfsApp := filepath.Join(vfsRoot, filepath.Base(s.appDir))
	imports := map[string]string{"file:///": deniedScheme + "/"}
	for _, dir := range []string{
		s.deployDir, s.entriesDir,
		filepath.Join(vfsApp, mustRel(s.appDir, s.deployDir)),
		filepath.Join(vfsApp, mustRel(s.appDir, s.entriesDir)),
	} {
		imports[fileURL(dir)] = fileURL(dir)
	}
	b, _ := json.MarshalIndent(map[string]any{"imports": imports}, "", "  ")
	return append(b, '\n')
}

func mustRel(base, p string) string {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		panic(err)
	}
	return rel
}

// prepareEntries writes the shims, stop markers and import map of an entries
// dir. They are rewritten once per process, so an upgraded hoard never runs an
// older shim or map left in DATA_DIR.
func (rt *Runtime) prepareEntries(s sandbox) error {
	if _, ok := rt.prepared.Load(s.entriesDir); ok {
		return nil
	}
	rt.entryMu.Lock()
	defer rt.entryMu.Unlock()
	if _, ok := rt.prepared.Load(s.entriesDir); ok {
		return nil
	}
	if err := os.MkdirAll(s.entriesDir, 0o750); err != nil {
		return err
	}
	if err := writeStopMarkers(s.appDir); err != nil {
		return err
	}
	files := map[string][]byte{
		"deno.json":    importMap(s),
		"package.json": []byte("{}\n"),
	}
	// scrub.js is shared with the main service and event worker.
	for name, src := range map[string]string{
		"prelude.js": "js/user/prelude.js",
		"runtime.js": "js/user/runtime.js",
		"scrub.js":   "js/scrub.js",
	} {
		b, err := jsFS.ReadFile(src)
		if err != nil {
			return err
		}
		files[name] = b
	}
	for name, b := range files {
		dst := filepath.Join(s.entriesDir, name)
		if old, err := os.ReadFile(dst); err == nil && string(old) == string(b) {
			continue
		}
		if err := writeAtomic(dst, b); err != nil {
			return err
		}
	}
	rt.prepared.Store(s.entriesDir, true)
	return nil
}

// entryFile writes (once) the entry module for a function: it imports the
// prelude first, then the app's module, then starts the shim. Entries live
// outside the deployment tree, so apps can't upload or overwrite them.
func (rt *Runtime) entryFile(c Call) (string, sandbox, error) {
	s, err := resolveDirs(c)
	if err != nil {
		return "", s, err
	}
	if err := rt.prepareEntries(s); err != nil {
		return "", s, err
	}
	sum := sha256.Sum256([]byte(strings.Join(c.Script, "/")))
	path := filepath.Join(s.entriesDir, "fn-"+hex.EncodeToString(sum[:8])+".js")
	if _, err := os.Stat(path); err == nil {
		return path, s, nil
	}
	rel, err := filepath.Rel(s.entriesDir, s.deployDir)
	if err != nil {
		return "", s, err
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")
	segs = append(segs, c.Script...)
	for i, seg := range segs {
		if seg != ".." {
			segs[i] = url.PathEscape(seg)
		}
	}
	spec, _ := json.Marshal(strings.Join(segs, "/"))
	src := fmt.Sprintf("import \"./prelude.js\";\nimport mod from %s;\nimport { start } from \"./runtime.js\";\nstart(mod);\n", spec)
	if err := writeAtomic(path, []byte(src)); err != nil {
		return "", s, err
	}
	return path, s, nil
}

// dataDirs is DATA_DIR as given and with symlinks resolved, as a JSON array.
func dataDirs(dir string) string {
	dirs := []string{dir}
	if abs, err := filepath.Abs(dir); err == nil {
		dirs = []string{abs}
		if r, err := filepath.EvalSymlinks(abs); err == nil && r != abs {
			dirs = append(dirs, r)
		}
	}
	b, _ := json.Marshal(dirs)
	return string(b)
}

func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Result summarizes a finished invocation for metering and logs.
type Result struct {
	Status    int
	Bytes     int64
	ErrorCode string // set by the main service for runtime-side failures
	// ErrorMessage explains ErrorCode (exception text, boot error) for
	// function logs. Never sent to the visitor by this field.
	ErrorMessage string
}

// Serve runs c and streams the response to w.
func (rt *Runtime) Serve(w http.ResponseWriter, r *http.Request, c Call) Result {
	p, err := rt.ensure()
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return writeErr(w, http.StatusServiceUnavailable, "functions_unavailable",
				"Functions are not available on this server: "+strings.TrimPrefix(err.Error(), ErrUnavailable.Error()+": "))
		}
		slog.Error("edge-runtime start", "err", err)
		return writeErr(w, http.StatusServiceUnavailable, "runtime_unavailable", "The function runtime is unavailable. Try again shortly.")
	}
	entry, sb, err := rt.entryFile(c)
	if err != nil {
		slog.Error("function entry", "app", c.AppID, "err", err)
		return writeErr(w, http.StatusInternalServerError, "internal", "Could not prepare the function.")
	}

	ctx, cancel := context.WithTimeout(r.Context(), c.Limits.Wall)
	defer cancel()
	var body io.Reader = r.Body
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		body = nil
	}
	out, err := http.NewRequestWithContext(ctx, r.Method, "http://"+p.addr+"/fn", body)
	if err != nil {
		return writeErr(w, http.StatusBadRequest, "bad_request", "Bad request.")
	}
	out.ContentLength = r.ContentLength
	if body == nil {
		out.ContentLength = 0
	}
	out.Header = forwardHeaders(r.Header)
	limits, _ := json.Marshal(c.Limits)
	set := out.Header.Set
	set("X-Hoard-Secret", rt.opts.Secret)
	set("X-Hoard-Entry", entry)
	set("X-Hoard-Service", sb.appDir)
	set("X-Hoard-Deploy-Dir", sb.deployDir)
	set("X-Hoard-App", c.AppID)
	set("X-Hoard-Org", c.OrgID)
	set("X-Hoard-Deploy", c.DeployID)
	set("X-Hoard-URL", c.PublicURL)
	set("X-Hoard-Ref", c.Ref)
	set("X-Hoard-KV-Token", c.KVToken)
	set("X-Hoard-Connectors-Token", c.ConnectorsToken)
	if c.ViewerToken != "" {
		set("X-Hoard-Viewer-Token", c.ViewerToken)
	}
	if c.RequestID != "" {
		set("X-Hoard-Request-Id", c.RequestID)
	}
	set("X-Hoard-Limits", string(limits))
	// One pool per app/deployment/function/limits: a redeploy or a quota
	// change gets fresh isolates instead of reusing old code or limits.
	set("X-Hoard-Pool", fmt.Sprintf("%s:%s:%s:%s", c.AppID, c.DeployID, filepath.Base(entry), limits))

	res, err := rt.client.Do(out)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return writeErr(w, http.StatusGatewayTimeout, "wall_timeout",
				fmt.Sprintf("Function did not answer within %s.", c.Limits.Wall))
		}
		if r.Context().Err() != nil {
			return Result{Status: 499, ErrorCode: "canceled"}
		}
		slog.Warn("edge-runtime proxy", "app", c.AppID, "err", err)
		return writeErr(w, http.StatusBadGateway, "runtime_error", "The function runtime failed. Try again.")
	}
	defer res.Body.Close()
	code := res.Header.Get("X-Hoard-Error")
	msg, _ := url.PathUnescape(res.Header.Get("X-Hoard-Error-Message"))
	for k, vs := range res.Header {
		if isHop(k) || strings.HasPrefix(strings.ToLower(k), "x-hoard-") {
			continue
		}
		w.Header()[k] = vs
	}
	w.WriteHeader(res.StatusCode)
	n := copyFlush(w, res.Body)
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && code == "" {
		code = "wall_timeout"
		msg = fmt.Sprintf("Function did not finish its response within %s.", c.Limits.Wall)
	}
	return Result{Status: res.StatusCode, Bytes: n, ErrorCode: code, ErrorMessage: msg}
}

func writeErr(w http.ResponseWriter, status int, code, msg string) Result {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	n, _ := w.Write(append(b, '\n'))
	return Result{Status: status, Bytes: int64(n), ErrorCode: code, ErrorMessage: msg}
}

// forwardHeaders copies client headers minus hop-by-hop and internal ones.
func forwardHeaders(src http.Header) http.Header {
	dst := make(http.Header, len(src))
	for k, vs := range src {
		if isHop(k) || strings.HasPrefix(strings.ToLower(k), "x-hoard-") {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
	return dst
}

func isHop(k string) bool {
	switch strings.ToLower(k) {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}

func copyFlush(w http.ResponseWriter, src io.Reader) int64 {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return total
			}
			total += int64(n)
			_ = rc.Flush()
		}
		if err != nil {
			return total
		}
	}
}

// Event is one report from the event worker: a worker lifecycle event with
// CPU usage, or (Type "Log") one console line.
type Event struct {
	App    string `json:"app"`
	Org    string `json:"org"`
	Deploy string `json:"deploy"`
	CPUMs  int64  `json:"cpuMs"`
	Type   string `json:"type"`
	Detail string `json:"detail"`

	// Log events: level (debug, info, warn, error), the request id the
	// isolate tagged the line with ("" outside a request), the text, and
	// when it was printed (unix ms).
	Level     string `json:"level,omitempty"`
	RequestID string `json:"requestId,omitempty"`
	Message   string `json:"message,omitempty"`
	TS        int64  `json:"ts,omitempty"`
}

// EventsHandler receives batches from the event worker (POST JSON array,
// authenticated by the per-process secret).
func (rt *Runtime) EventsHandler(onEvent func(Event)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Hoard-Secret")), []byte(rt.opts.Secret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var evs []Event
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&evs); err != nil {
			http.Error(w, "bad events", http.StatusBadRequest)
			return
		}
		for _, e := range evs {
			onEvent(e)
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
