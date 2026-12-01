package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed runtime/supervisor.js
var supervisorJS []byte

const (
	defaultFunctionTimeout = 30 * time.Second
	workerdProbeTimeout    = 2 * time.Second
	workerdStartTimeout    = 15 * time.Second
	workerdStopTimeout     = 5 * time.Second

	kvTokenHeader   = "X-Hoard-KV-Token"
	secretHeader    = "X-Hoard-Secret"
	kvMaxKeyBytes   = 128
	kvMaxValueBytes = 1 << 20
	kvMaxKeys       = 10000
)

// WorkerdOptions configures WorkerdRunner.
type WorkerdOptions struct {
	// Bin is the workerd binary; empty means "workerd" on PATH.
	Bin string
	// AppsRoot is <DATA_DIR>/apps. Function files are read from it and the
	// per-app KV lives under <AppsRoot>/<tenant>/<id>/kv.
	AppsRoot string
	// Timeout bounds the wait for response headers from a function. Zero means 30s.
	Timeout time.Duration
}

// WorkerdRunner runs app functions in a workerd child process. The child is
// started lazily on the first call and restarted after a crash or a wedged
// isolate (a `while(true){}` in user code blocks the whole process).
type WorkerdRunner struct {
	opts   WorkerdOptions
	kvKey  []byte
	secret string // proves to the supervisor that a request came from hoard
	kv     *kvAPI
	client *http.Client

	mu     sync.Mutex // guards every field below and serializes start/restart
	closed bool
	tmpDir string
	httpLn net.Listener
	kvLn   net.Listener
	kvSrv  *http.Server
	cur    *workerdProc
}

type workerdProc struct {
	cmd  *exec.Cmd
	addr string // 127.0.0.1:port of the listener workerd serves
	done chan struct{}
}

// NewWorkerdRunner returns a runner that has not started workerd yet.
func NewWorkerdRunner(opts WorkerdOptions) *WorkerdRunner {
	if opts.Bin == "" {
		opts.Bin = "workerd"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultFunctionTimeout
	}
	if abs, err := filepath.Abs(opts.AppsRoot); err == nil {
		opts.AppsRoot = abs
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("workerd: generate KV key: " + err.Error())
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic("workerd: generate secret: " + err.Error())
	}
	return &WorkerdRunner{
		opts:   opts,
		kvKey:  key,
		secret: hex.EncodeToString(secret),
		kv:     newKVAPI(key, opts.AppsRoot),
		client: &http.Client{Transport: &http.Transport{
			DisableCompression:  true, // pass bodies through byte-for-byte
			MaxIdleConnsPerHost: 64,
			IdleConnTimeout:     30 * time.Second,
		}},
	}
}

// ServeFunction implements FunctionRunner.
func (r *WorkerdRunner) ServeFunction(w http.ResponseWriter, req *http.Request, fn FunctionCall) {
	if !validTenantName(fn.Tenant) || !validID(fn.AppID) || !validScript(fn) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	p, err := r.ensureRunning()
	if err != nil {
		log.Printf("workerd: start: %v", err)
		writeErr(w, http.StatusBadGateway, "function runtime unavailable")
		return
	}

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()

	// The timeout covers only the wait for response headers; long-lived
	// bodies (streams, large downloads) are not cut off.
	var mu sync.Mutex
	headersIn, timedOut := false, false
	timer := time.AfterFunc(r.opts.Timeout, func() {
		mu.Lock()
		defer mu.Unlock()
		if !headersIn {
			timedOut = true
			cancel()
		}
	})

	out, err := http.NewRequestWithContext(ctx, req.Method, "http://"+p.addr+"/__hoard/run", req.Body)
	if err != nil {
		timer.Stop()
		writeErr(w, http.StatusBadGateway, "function runtime error")
		return
	}
	out.ContentLength = req.ContentLength
	out.Header = forwardHeaders(req.Header)
	out.Header.Set("X-Hoard-Script", fn.Script)
	out.Header.Set("X-Hoard-Version", fn.Version)
	out.Header.Set("X-Hoard-App", fn.Tenant+"/"+fn.AppID)
	out.Header.Set("X-Hoard-URL", fn.PublicURL)
	out.Header.Set(kvTokenHeader, kvToken(r.kvKey, fn.Tenant, fn.AppID))
	out.Header.Set(secretHeader, r.secret)

	resp, err := r.client.Do(out)
	mu.Lock()
	headersIn = true
	expired := timedOut
	mu.Unlock()
	timer.Stop()

	if err != nil {
		if expired {
			// Distinguish "slow function" from "wedged process": only the latter is killed.
			r.killIfUnresponsive(p)
			writeErr(w, http.StatusGatewayTimeout, "function timed out")
			return
		}
		log.Printf("workerd: proxy %s: %v", fn.Script, err)
		writeErr(w, http.StatusBadGateway, "function runtime error")
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		if isHopHeader(k) {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	copyFlush(w, resp.Body)
}

// Close kills workerd, closes the listeners and removes the generated config.
func (r *WorkerdRunner) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	cur := r.cur
	r.cur = nil
	if r.httpLn != nil {
		_ = r.httpLn.Close()
	}
	if r.kvSrv != nil {
		_ = r.kvSrv.Close()
	}
	tmp := r.tmpDir
	r.mu.Unlock()

	r.client.CloseIdleConnections()
	if cur != nil {
		_ = cur.cmd.Process.Kill()
		select {
		case <-cur.done:
		case <-time.After(workerdStopTimeout):
		}
	}
	if tmp != "" {
		return os.RemoveAll(tmp)
	}
	return nil
}

// ensureRunning returns a live workerd, starting one if needed. Holding mu
// across the start makes concurrent first requests wait for one process.
func (r *WorkerdRunner) ensureRunning() (*workerdProc, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("runner closed")
	}
	if r.cur != nil {
		select {
		case <-r.cur.done:
			r.cur = nil
		default:
			return r.cur, nil
		}
	}
	p, err := r.startLocked()
	if err != nil {
		return nil, err
	}
	r.cur = p
	return p, nil
}

// startLocked must be called with mu held.
func (r *WorkerdRunner) startLocked() (*workerdProc, error) {
	if err := r.prepareLocked(); err != nil {
		return nil, err
	}
	// workerd serves on a listener we own, so the port stays fixed across
	// restarts and connections queue in the kernel while a child is starting.
	lf, err := r.httpLn.(*net.TCPListener).File()
	if err != nil {
		return nil, err
	}
	defer lf.Close()

	cmd := exec.Command(r.opts.Bin, "serve", "--experimental",
		"--socket-fd", "http=3", filepath.Join(r.tmpDir, "config.capnp"))
	cmd.Dir = r.tmpDir
	cmd.ExtraFiles = []*os.File{lf} // becomes fd 3 in the child
	killWithParent(cmd)
	cmd.Stdout = logWriter{}
	cmd.Stderr = logWriter{}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", r.opts.Bin, err)
	}
	p := &workerdProc{cmd: cmd, addr: r.httpLn.Addr().String(), done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		log.Printf("workerd: pid %d exited: %v", cmd.Process.Pid, err)
		close(p.done)
		r.mu.Lock()
		if r.cur == p {
			r.cur = nil
		}
		r.mu.Unlock()
	}()

	deadline := time.Now().Add(workerdStartTimeout)
	for {
		select {
		case <-p.done:
			return nil, errors.New("workerd exited during startup")
		default:
		}
		if r.probe(p.addr) == nil {
			log.Printf("workerd: pid %d ready on %s", cmd.Process.Pid, p.addr)
			return p, nil
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			return nil, errors.New("workerd not ready before deadline")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// prepareLocked creates the listeners and the private config dir once.
func (r *WorkerdRunner) prepareLocked() error {
	if r.httpLn == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		r.httpLn = ln
	}
	if r.kvLn == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return fmt.Errorf("kv listen: %w", err)
		}
		r.kvLn = ln
		r.kvSrv = &http.Server{Handler: r.kv, ReadHeaderTimeout: 10 * time.Second}
		go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(r.kvSrv, ln)
	}
	if r.tmpDir != "" {
		return nil
	}
	dir, err := os.MkdirTemp("", "hoard-workerd-")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "supervisor.js"), supervisorJS, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	cfg := workerdConfig(r.opts.AppsRoot, r.kvLn.Addr().String(), r.secret)
	if err := os.WriteFile(filepath.Join(dir, "config.capnp"), []byte(cfg), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	r.tmpDir = dir
	return nil
}

// probe calls the supervisor's health route with a short deadline.
func (r *WorkerdRunner) probe(addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), workerdProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/__hoard/health", nil)
	if err != nil {
		return err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: status %d", resp.StatusCode)
	}
	return nil
}

// killIfUnresponsive is the watchdog step after a timeout. A busy but healthy
// workerd is left alone; a process that cannot answer the probe is SIGKILLed
// so the next request restarts it.
func (r *WorkerdRunner) killIfUnresponsive(p *workerdProc) {
	if err := r.probe(p.addr); err == nil {
		return
	}
	log.Printf("workerd: pid %d unresponsive after timeout, killing", p.cmd.Process.Pid)
	r.mu.Lock()
	if r.cur == p {
		r.cur = nil
	}
	r.mu.Unlock()
	_ = p.cmd.Process.Kill()
}

// workerdConfig renders the capnp config. The http socket is overridden by
// --socket-fd, so its address is a placeholder.
func workerdConfig(appsRoot, kvAddr, secret string) string {
	return fmt.Sprintf(`using Workerd = import "/workerd/workerd.capnp";

const config :Workerd.Config = (
  services = [
    (name = "main", worker = .supervisor),
    (name = "apps", disk = (path = %s, writable = false)),
    (name = "internet", network = (allow = ["public"], deny = ["private", "local"], tlsOptions = (trustBrowserCas = true))),
    (name = "kv", external = (address = %s, http = ())),
  ],
  sockets = [(name = "http", address = "127.0.0.1:0", http = (), service = "main")],
);

const supervisor :Workerd.Worker = (
  modules = [(name = "supervisor.js", esModule = embed "supervisor.js")],
  compatibilityDate = "2026-11-01",
  bindings = [
    (name = "LOADER", workerLoader = (id = "hoard")),
    (name = "APPS", service = "apps"),
    (name = "NET", service = "internet"),
    (name = "KV", service = "kv"),
    (name = "SECRET", text = %s),
  ],
);
`, strconv.Quote(appsRoot), strconv.Quote(kvAddr), strconv.Quote(secret))
}

// validScript requires the route file to sit under the app's own directory.
func validScript(fn FunctionCall) bool {
	return strings.HasPrefix(fn.Script, fn.Tenant+"/"+fn.AppID+"/") && path.Clean(fn.Script) == fn.Script
}

// forwardHeaders copies client headers minus hop-by-hop and internal X-Hoard-* ones.
func forwardHeaders(src http.Header) http.Header {
	dst := make(http.Header, len(src))
	for k, vs := range src {
		if isHopHeader(k) || strings.HasPrefix(strings.ToLower(k), "x-hoard-") {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
	return dst
}

func isHopHeader(k string) bool {
	switch strings.ToLower(k) {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}

func copyFlush(w http.ResponseWriter, src io.Reader) {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil {
			return
		}
	}
}

// logWriter sends workerd output to the Go log, one line per entry.
type logWriter struct{}

func (logWriter) Write(p []byte) (int, error) {
	for _, line := range bytes.Split(bytes.TrimRight(p, "\n"), []byte("\n")) {
		log.Printf("workerd: %s", line)
	}
	return len(p), nil
}

// kvToken binds a KV credential to one app. Only the supervisor for that app
// ever receives it, and the KV API recomputes it for the app named in the URL.
func kvToken(key []byte, tenant, id string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(tenant + "/" + id))
	return hex.EncodeToString(m.Sum(nil))
}

// kvAPI is the internal per-app KV store, served on a loopback listener:
//
//	GET    /kv/{tenant}/{id}/get?key=K     -> 200 text/plain | 404
//	PUT    /kv/{tenant}/{id}/put?key=K     body = value      -> 204
//	DELETE /kv/{tenant}/{id}/delete?key=K                    -> 204
//	GET    /kv/{tenant}/{id}/list?prefix=P -> 200 JSON string array
//
// Every call must carry X-Hoard-KV-Token for the app in the path.
type kvAPI struct {
	key     []byte
	apps    string
	maxKeys int
	mux     *http.ServeMux

	mu sync.Mutex // serializes writes so the key-count check is exact
}

func newKVAPI(key []byte, appsRoot string) *kvAPI {
	k := &kvAPI{key: key, apps: appsRoot, maxKeys: kvMaxKeys, mux: http.NewServeMux()}
	k.mux.HandleFunc("GET /kv/{tenant}/{id}/get", k.handleGet)
	k.mux.HandleFunc("PUT /kv/{tenant}/{id}/put", k.handlePut)
	k.mux.HandleFunc("DELETE /kv/{tenant}/{id}/delete", k.handleDelete)
	k.mux.HandleFunc("GET /kv/{tenant}/{id}/list", k.handleList)
	return k
}

func (k *kvAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) { k.mux.ServeHTTP(w, r) }

// authorize checks the name, token and app directory. It returns the app's kv dir.
func (k *kvAPI) authorize(w http.ResponseWriter, r *http.Request) (string, bool) {
	tenant, id := r.PathValue("tenant"), r.PathValue("id")
	if !validTenantName(tenant) || !validID(id) {
		writeErr(w, http.StatusNotFound, "not found")
		return "", false
	}
	want := kvToken(k.key, tenant, id)
	if !hmac.Equal([]byte(r.Header.Get(kvTokenHeader)), []byte(want)) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return "", false
	}
	appDir := filepath.Join(k.apps, tenant, id)
	if fi, err := os.Stat(appDir); err != nil || !fi.IsDir() {
		writeErr(w, http.StatusNotFound, "app not found")
		return "", false
	}
	return filepath.Join(appDir, "kv"), true
}

// keyParam returns the ?key= value after checking it is present and within limits.
func keyParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := r.URL.Query().Get("key")
	if key == "" {
		writeErr(w, http.StatusBadRequest, "key required")
		return "", false
	}
	if len(key) > kvMaxKeyBytes {
		writeErr(w, http.StatusBadRequest, "key too long (max 128 bytes)")
		return "", false
	}
	return key, true
}

// kvFile names a key's file by its hex encoding. Temp files start with "." and
// never decode, so they are skipped by list and count.
func kvFile(kvDir, key string) string {
	return filepath.Join(kvDir, hex.EncodeToString([]byte(key)))
}

func (k *kvAPI) handleGet(w http.ResponseWriter, r *http.Request) {
	kvDir, ok := k.authorize(w, r)
	if !ok {
		return
	}
	key, ok := keyParam(w, r)
	if !ok {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	b, err := os.ReadFile(kvFile(kvDir, key))
	if errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "key not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "kv read failed")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(b)
}

func (k *kvAPI) handlePut(w http.ResponseWriter, r *http.Request) {
	kvDir, ok := k.authorize(w, r)
	if !ok {
		return
	}
	key, ok := keyParam(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, kvMaxValueBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, "value too large (max 1 MiB)")
			return
		}
		writeErr(w, http.StatusBadRequest, "read body failed")
		return
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	final := kvFile(kvDir, key)
	if _, err := os.Stat(final); errors.Is(err, fs.ErrNotExist) {
		n, err := countKeys(kvDir)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "kv count failed")
			return
		}
		if n >= k.maxKeys {
			writeErr(w, http.StatusRequestEntityTooLarge, "too many keys (max 10000)")
			return
		}
	}
	if err := writeFileAtomic(kvDir, final, body); err != nil {
		log.Printf("kv: put: %v", err)
		writeErr(w, http.StatusInternalServerError, "kv write failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (k *kvAPI) handleDelete(w http.ResponseWriter, r *http.Request) {
	kvDir, ok := k.authorize(w, r)
	if !ok {
		return
	}
	key, ok := keyParam(w, r)
	if !ok {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := os.Remove(kvFile(kvDir, key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "kv delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (k *kvAPI) handleList(w http.ResponseWriter, r *http.Request) {
	kvDir, ok := k.authorize(w, r)
	if !ok {
		return
	}
	prefix := r.URL.Query().Get("prefix")
	k.mu.Lock()
	defer k.mu.Unlock()
	entries, err := os.ReadDir(kvDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "kv list failed")
		return
	}
	keys := []string{}
	for _, e := range entries {
		b, err := hex.DecodeString(e.Name())
		if err != nil || !strings.HasPrefix(string(b), prefix) {
			continue
		}
		keys = append(keys, string(b))
	}
	sort.Strings(keys)
	writeJSON(w, http.StatusOK, keys)
}

// countKeys counts stored keys, ignoring temp files. Caller holds kvAPI.mu.
func countKeys(kvDir string) (int, error) {
	entries, err := os.ReadDir(kvDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			n++
		}
	}
	return n, nil
}

// writeFileAtomic writes via a temp file in the same dir and renames it into place.
func writeFileAtomic(dir, final string, data []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), final)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
	}
	return werr
}
