package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testTenant = "acme"
	testAppA   = "app1a"
	testAppB   = "app1b"
)

// kvCall performs one request against the internal KV API.
func kvCall(t *testing.T, h http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set(kvTokenHeader, token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestKVTokenBindsApp(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	a := kvToken(key, testTenant, testAppA)
	if a != kvToken(key, testTenant, testAppA) {
		t.Fatal("token not deterministic")
	}
	if a == kvToken(key, testTenant, testAppB) {
		t.Fatal("tokens for different apps must differ")
	}
	if a == kvToken([]byte("another-key-another-key-another!"), testTenant, testAppA) {
		t.Fatal("token must depend on the runner key")
	}
}

func TestKVAPIAuthAndLimits(t *testing.T) {
	root := t.TempDir()
	mkApp(t, root, testTenant, testAppA)
	mkApp(t, root, testTenant, testAppB)
	key := []byte("0123456789abcdef0123456789abcdef")
	k := newKVAPI(key, root)
	k.maxKeys = 2
	tokA := kvToken(key, testTenant, testAppA)
	tokB := kvToken(key, testTenant, testAppB)

	// Token for A cannot act on B, even with a valid path.
	if rec := kvCall(t, k, "PUT", "/kv/acme/"+testAppB+"/put?key=x", tokA, "v"); rec.Code != http.StatusForbidden {
		t.Fatalf("forged token: got %d, want 403", rec.Code)
	}
	if rec := kvCall(t, k, "PUT", "/kv/acme/"+testAppA+"/put?key=x", "", "v"); rec.Code != http.StatusForbidden {
		t.Fatalf("missing token: got %d, want 403", rec.Code)
	}
	if rec := kvCall(t, k, "GET", "/kv/acme/nosuch1/get?key=x", kvToken(key, testTenant, "nosuch1"), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing app: got %d, want 404", rec.Code)
	}
	if rec := kvCall(t, k, "GET", "/kv/Bad_Tenant/"+testAppA+"/get?key=x", tokA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("invalid tenant: got %d, want 404", rec.Code)
	}

	put := func(key, val string) *httptest.ResponseRecorder {
		return kvCall(t, k, "PUT", "/kv/acme/"+testAppA+"/put?key="+key, tokA, val)
	}
	if rec := put("", "v"); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty key: got %d, want 400", rec.Code)
	}
	if rec := put(strings.Repeat("k", kvMaxKeyBytes+1), "v"); rec.Code != http.StatusBadRequest {
		t.Fatalf("long key: got %d, want 400", rec.Code)
	}
	if rec := put("big", strings.Repeat("v", kvMaxValueBytes+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("big value: got %d, want 413", rec.Code)
	}
	if rec := put("one", "1"); rec.Code != http.StatusNoContent {
		t.Fatalf("put one: got %d", rec.Code)
	}
	if rec := put("two", "2"); rec.Code != http.StatusNoContent {
		t.Fatalf("put two: got %d", rec.Code)
	}
	if rec := put("three", "3"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("quota: got %d, want 413", rec.Code)
	}
	// Overwriting an existing key is not a new key, so it passes the quota.
	if rec := put("one", "1b"); rec.Code != http.StatusNoContent {
		t.Fatalf("overwrite at quota: got %d", rec.Code)
	}
	if rec := kvCall(t, k, "GET", "/kv/acme/"+testAppA+"/get?key=one", tokA, ""); rec.Body.String() != "1b" {
		t.Fatalf("get after overwrite = %q", rec.Body.String())
	}
	if rec := kvCall(t, k, "GET", "/kv/acme/"+testAppA+"/get?key=none", tokA, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get missing key: got %d, want 404", rec.Code)
	}

	rec := kvCall(t, k, "GET", "/kv/acme/"+testAppA+"/list?prefix=t", tokA, "")
	var keys []string
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil || len(keys) != 1 || keys[0] != "two" {
		t.Fatalf("list prefix=t = %q (%v)", rec.Body.String(), err)
	}
	if rec := kvCall(t, k, "DELETE", "/kv/acme/"+testAppA+"/delete?key=two", tokA, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d", rec.Code)
	}
	if rec := kvCall(t, k, "DELETE", "/kv/acme/"+testAppA+"/delete?key=two", tokA, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete is idempotent: got %d", rec.Code)
	}
	// B's KV is untouched by A's writes.
	rec = kvCall(t, k, "GET", "/kv/acme/"+testAppB+"/list", tokB, "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("app B list = %q, want []", rec.Body.String())
	}
}

func TestValidScript(t *testing.T) {
	ok := FunctionCall{Tenant: testTenant, AppID: testAppA, Script: testTenant + "/" + testAppA + "/files/api/a.js"}
	if !validScript(ok) {
		t.Fatal("expected valid script")
	}
	for _, s := range []string{
		testTenant + "/" + testAppB + "/files/api/a.js",
		testTenant + "/" + testAppA + "/../" + testAppB + "/files/api/a.js",
		"/" + testTenant + "/" + testAppA + "/files/api/a.js",
	} {
		fn := ok
		fn.Script = s
		if validScript(fn) {
			t.Fatalf("script %q should be rejected", s)
		}
	}
}

// --- integration tests: need a workerd binary in WORKERD_BIN ---

// mkApp creates <root>/<tenant>/<id>/files and returns the files dir.
func mkApp(t *testing.T, root, tenant, id string) string {
	t.Helper()
	dir := filepath.Join(root, tenant, id, "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeRoute writes files/api/<name> for an app and returns its FunctionCall.
func writeRoute(t *testing.T, root, tenant, id, name, src, version string) FunctionCall {
	t.Helper()
	dir := filepath.Join(mkApp(t, root, tenant, id), "api")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return FunctionCall{
		Tenant:    tenant,
		AppID:     id,
		Script:    tenant + "/" + id + "/files/api/" + name,
		Version:   version,
		PublicURL: "https://hoard.test/t/" + tenant + "/f/" + id + "/api/" + name + "?q=1",
	}
}

func workerdTest(t *testing.T, timeout time.Duration) (*WorkerdRunner, string) {
	t.Helper()
	bin := os.Getenv("WORKERD_BIN")
	if bin == "" {
		t.Skip("set WORKERD_BIN to run workerd integration tests")
	}
	root := t.TempDir()
	r := NewWorkerdRunner(WorkerdOptions{Bin: bin, AppsRoot: root, Timeout: timeout})
	t.Cleanup(func() { _ = r.Close() })
	return r, root
}

func serveFn(r *WorkerdRunner, method, body string, fn FunctionCall) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, fn.PublicURL, strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeFunction(rec, req, fn)
	return rec
}

func TestWorkerdExportStyles(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	fnFn := writeRoute(t, root, testTenant, testAppA, "fn.js",
		`export default async function (req) { return new Response("fn:" + new URL(req.url).searchParams.get("q")); }`, "1")
	objFn := writeRoute(t, root, testTenant, testAppA, "obj.js",
		`export default { fetch(req, env, ctx) { return new Response("obj:" + typeof env.KV.get + ":" + (typeof env.NET)); } };`, "1")

	if rec := serveFn(r, "GET", "", fnFn); rec.Code != 200 || rec.Body.String() != "fn:1" {
		t.Fatalf("function style: %d %q", rec.Code, rec.Body.String())
	}
	if rec := serveFn(r, "GET", "", objFn); rec.Code != 200 || rec.Body.String() != "obj:function:undefined" {
		t.Fatalf("object style: %d %q", rec.Code, rec.Body.String())
	}
}

func TestWorkerdRequestURLAndBody(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	fn := writeRoute(t, root, testTenant, testAppA, "echo.js", `export default async function (req) {
  const h = [...req.headers.keys()].filter(k => k.startsWith("x-hoard")).length;
  return Response.json({ url: req.url, method: req.method, body: await req.text(), hoardHeaders: h, ua: req.headers.get("x-user") });
}`, "1")
	req := httptest.NewRequest("POST", fn.PublicURL, strings.NewReader("hello body"))
	req.Header.Set("X-Hoard-App", "evil/app")
	req.Header.Set("X-Hoard-KV-Token", "forged")
	req.Header.Set("X-User", "u1")
	rec := httptest.NewRecorder()
	r.ServeFunction(rec, req, fn)

	var got struct {
		URL          string `json:"url"`
		Method       string `json:"method"`
		Body         string `json:"body"`
		HoardHeaders int    `json:"hoardHeaders"`
		UA           string `json:"ua"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if got.URL != fn.PublicURL {
		t.Fatalf("req.url = %q, want %q", got.URL, fn.PublicURL)
	}
	if got.Method != "POST" || got.Body != "hello body" {
		t.Fatalf("method/body = %s %q", got.Method, got.Body)
	}
	if got.HoardHeaders != 0 {
		t.Fatalf("X-Hoard-* leaked into function: %d", got.HoardHeaders)
	}
	if got.UA != "u1" {
		t.Fatalf("client header lost: %q", got.UA)
	}
}

func TestWorkerdHotReload(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	fn := writeRoute(t, root, testTenant, testAppA, "v.js", `export default () => new Response("one")`, "1")
	if rec := serveFn(r, "GET", "", fn); rec.Body.String() != "one" {
		t.Fatalf("v1 = %q", rec.Body.String())
	}
	fn2 := writeRoute(t, root, testTenant, testAppA, "v.js", `export default () => new Response("two")`, "2")
	if rec := serveFn(r, "GET", "", fn2); rec.Body.String() != "two" {
		t.Fatalf("v2 = %q", rec.Body.String())
	}
}

func TestWorkerdKVAcrossRequestsAndIsolation(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	put := writeRoute(t, root, testTenant, testAppA, "kv.js", `export default async function (req, env) {
  const u = new URL(req.url);
  const op = u.searchParams.get("op");
  const k = u.searchParams.get("k");
  if (op === "put") { await env.KV.put(k, u.searchParams.get("v")); return new Response("ok"); }
  if (op === "get") { const v = await env.KV.get(k); return new Response(v === null ? "null" : v); }
  if (op === "del") { await env.KV.delete(k); return new Response("ok"); }
  if (op === "list") return Response.json(await env.KV.list({ prefix: k }));
  return new Response("bad op", { status: 400 });
}`, "1")
	// Same source, app B: the function text is per-app but the mechanism is identical.
	getB := writeRoute(t, root, testTenant, testAppB, "kv.js", `export default async function (req, env) {
  const u = new URL(req.url);
  if (u.searchParams.get("op") === "list") return Response.json(await env.KV.list());
  const v = await env.KV.get(u.searchParams.get("k"));
  return new Response(v === null ? "null" : v);
}`, "1")

	mustOK := func(fn FunctionCall, q string) string {
		t.Helper()
		fn.PublicURL += "&" + q
		rec := serveFn(r, "GET", "", fn)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %q", q, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	mustOK(put, "op=put&k=user:1&v=hello%20%E2%9C%93")
	if got := mustOK(put, "op=get&k=user:1"); got != "hello ✓" {
		t.Fatalf("get across requests = %q", got)
	}
	mustOK(put, "op=put&k=user:2&v=two")
	if got := mustOK(put, "op=list&k=user:"); got != `["user:1","user:2"]` {
		t.Fatalf("list = %q", got)
	}
	mustOK(put, "op=del&k=user:1")
	if got := mustOK(put, "op=get&k=user:1"); got != "null" {
		t.Fatalf("after delete = %q", got)
	}

	// App B cannot see app A's keys.
	if got := mustOK(getB, "k=user:2"); got != "null" {
		t.Fatalf("app B read app A key: %q", got)
	}
	if got := mustOK(getB, "op=list"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("app B list = %q", got)
	}

	// Raw KV listener: app A's token must not open app B's store.
	tokA := kvToken(r.kvKey, testTenant, testAppA)
	rawURL := "http://" + r.kvLn.Addr().String() + "/kv/" + testTenant + "/" + testAppB + "/list"
	req, _ := http.NewRequest("GET", rawURL, nil)
	req.Header.Set(kvTokenHeader, tokA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("forged KV token: got %d, want 403", resp.StatusCode)
	}
}

func TestWorkerdPublicOnlyNetwork(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	var hits atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(200)
	}))
	defer local.Close()

	fn := writeRoute(t, root, testTenant, testAppA, "net.js", `export default async function (req) {
  const u = new URL(req.url).searchParams.get("u");
  try { const r = await fetch(u); return new Response("reached " + r.status); }
  catch (e) { return new Response("blocked"); }
}`, "1")
	fn.PublicURL += "&u=" + local.URL
	rec := serveFn(r, "GET", "", fn)
	if rec.Body.String() != "blocked" {
		t.Fatalf("loopback fetch: %d %q", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Fatalf("loopback server was reached %d times", hits.Load())
	}
}

func TestWorkerdWedgedFunctionTimesOutAndRestarts(t *testing.T) {
	const timeout = 2 * time.Second
	r, root := workerdTest(t, timeout)
	hello := writeRoute(t, root, testTenant, testAppA, "hello.js", `export default () => new Response("hi")`, "1")
	loop := writeRoute(t, root, testTenant, testAppA, "loop.js", `export default function () { while (true) {} }`, "1")

	if rec := serveFn(r, "GET", "", hello); rec.Body.String() != "hi" {
		t.Fatalf("warmup: %d %q", rec.Code, rec.Body.String())
	}
	firstPID := r.cur.cmd.Process.Pid

	start := time.Now()
	rec := serveFn(r, "GET", "", loop)
	elapsed := time.Since(start)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("wedged: got %d, want 504", rec.Code)
	}
	if elapsed < timeout || elapsed > timeout+workerdProbeTimeout+3*time.Second {
		t.Fatalf("504 after %s, expected about %s", elapsed, timeout)
	}

	rec = serveFn(r, "GET", "", hello)
	if rec.Code != 200 || rec.Body.String() != "hi" {
		t.Fatalf("after restart: %d %q", rec.Code, rec.Body.String())
	}
	if pid := r.cur.cmd.Process.Pid; pid == firstPID {
		t.Fatalf("workerd not restarted (pid %d still running)", pid)
	}
}

func TestWorkerdUserErrorIs500(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	fn := writeRoute(t, root, testTenant, testAppA, "boom.js",
		`export default function () { throw new Error("boom from user code"); }`, "1")
	rec := serveFn(r, "GET", "", fn)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "boom from user code") {
		t.Fatalf("user error: %d %q", rec.Code, rec.Body.String())
	}
}

func TestWorkerdMissingScript404(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	mkApp(t, root, testTenant, testAppA)
	fn := FunctionCall{
		Tenant:    testTenant,
		AppID:     testAppA,
		Script:    testTenant + "/" + testAppA + "/files/api/nope.js",
		Version:   "1",
		PublicURL: "https://hoard.test/nope",
	}
	if rec := serveFn(r, "GET", "", fn); rec.Code != http.StatusNotFound {
		t.Fatalf("missing script: got %d, want 404", rec.Code)
	}
}

func TestWorkerdCloseStopsProcess(t *testing.T) {
	r, root := workerdTest(t, 10*time.Second)
	fn := writeRoute(t, root, testTenant, testAppA, "hi.js", `export default () => new Response("hi")`, "1")
	if rec := serveFn(r, "GET", "", fn); rec.Body.String() != "hi" {
		t.Fatalf("warmup: %d", rec.Code)
	}
	p := r.cur
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		t.Fatal("workerd still running after Close")
	}
	if rec := serveFn(r, "GET", "", fn); rec.Code != http.StatusBadGateway {
		t.Fatalf("after Close: got %d, want 502", rec.Code)
	}
}
