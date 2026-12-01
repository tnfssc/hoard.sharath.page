package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer safe to read while a follow goroutine writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestLogsCommand(t *testing.T) {
	h := newHarness(t)
	h.env["HOARD_URL"], h.env["HOARD_TOKEN"] = h.srv.URL, h.key
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"index.html": "hi", "api/x.js": "export default () => new Response('x')"})
	h.must(ExitOK, "deploy", dir, "--app", "todo", "--create", "--json")

	// Off by default: nothing is recorded and the text output says how to turn it on.
	h.appGet("todo", "/api/x")
	h.must(ExitOK, "logs", "todo")
	if !strings.Contains(h.stderr.String(), "--enable") {
		t.Fatalf("off hint: %q", h.stderr.String())
	}
	if out := h.must(ExitOK, "logs", "todo", "--enable", "--json"); out["logsEnabled"] != true {
		t.Fatalf("enable: %v", out)
	}

	// No runtime in this harness: the invocation is recorded as a runtime error.
	h.appGet("todo", "/api/x?token=secret")
	out := h.must(ExitOK, "logs", "todo", "--json", "--level", "error", "--since", "10m")
	entries := out["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries: %v", out)
	}
	e := entries[0].(map[string]any)
	if e["kind"] != "request" || e["path"] != "/api/x" || e["outcome"] != "error" || e["status"] != float64(503) {
		t.Fatalf("request record: %v", e)
	}
	h.must(ExitOK, "logs", "todo")
	if line := h.stdout.String(); !strings.Contains(line, "GET /api/x 503 error") || !strings.Contains(line, e["requestId"].(string)[:8]) {
		t.Fatalf("text: %q", line)
	}
	h.must(ExitUsage, "logs", "todo", "--level", "loud")
	h.must(ExitUsage, "logs", "todo", "--enable", "--disable")
	h.must(ExitNotFound, "logs", "nope")

	// Follow: backlog, ready, then a new line as it happens.
	var stdout, stderr syncBuffer
	c := &ctx{Env: Env{Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return h.env[k] },
		HTTP: http.DefaultClient, Version: "test"}, json: true}
	cl, err := c.client()
	if err != nil {
		t.Fatal(err)
	}
	a, err := cl.mustApp("todo")
	if err != nil {
		t.Fatal(err)
	}
	fctx, cancel := context.WithCancel(context.Background())
	defer cancel() // a failed wait must not leave the tail holding the server open
	done := make(chan error, 1)
	go func() { done <- c.followLogs(fctx, cl, a, url.Values{"limit": {"1"}}) }()
	waitFor := func(what string, cond func(string) bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !cond(stdout.String()) {
			if time.Now().After(deadline) {
				t.Fatalf("no %s in %q", what, stdout.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor("ready", func(s string) bool { return strings.Contains(s, `{"event":"ready","logsEnabled":true}`) })
	h.appGet("todo", "/api/x")
	waitFor("live entry", func(s string) bool { return strings.Count(s, `"kind":"request"`) == 2 })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("follow: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Fatalf("not NDJSON: %q", l)
		}
	}
	if !strings.Contains(lines[0], `"path":"/api/x"`) {
		t.Fatalf("backlog first: %v", lines)
	}

	if out := h.must(ExitOK, "logs", "todo", "--disable", "--json"); out["logsEnabled"] != false {
		t.Fatalf("disable: %v", out)
	}
}

func TestPrintEntry(t *testing.T) {
	var b bytes.Buffer
	printEntry(&b, logEntry{TS: 0, Level: "error", RequestID: "0123456789abcdef", Kind: "log", Message: "boom\n  at x"})
	printEntry(&b, logEntry{TS: 0, Level: "info", Kind: "log", Message: "top"})
	got := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(got) != 3 || !strings.HasSuffix(got[0], "error 01234567  boom") || got[1] != strings.Repeat(" ", 29)+"  at x" ||
		!strings.HasSuffix(got[2], "info  -         top") {
		t.Fatalf("%q", got)
	}
}
