package fnlogs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/apps"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/quota"
	"hoard.sharath.page/server/internal/store"
)

// harness: org_1 (usr_a) and org_2 (usr_b), the apps service, function logs
// and the core API with the apps and logs routes.
type harness struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	apps   *apps.Service
	logs   *Service
	core   *httptest.Server
	tokens map[string]string
}

func newHarness(t *testing.T, driver string) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	st := store.New(conn)
	now := time.Now().UnixMilli()
	if _, err := st.Write(ctx, func(tx store.Tx) error {
		for i, u := range []string{"usr_a", "usr_b"} {
			if err := store.CreateUser(ctx, tx, &store.User{ID: u, Email: u + "@example.com", Name: u, PasswordHash: "x"}, now); err != nil {
				return err
			}
			org := fmt.Sprintf("org_%d", i+1)
			if err := store.CreateOrg(ctx, tx, &store.Org{ID: org, Slug: "acme" + org[4:], Name: org}, u, "mem_"+u, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := apps.NewService(st, filepath.Join(dir, "apps"), quota.BuiltinDefaults, nil)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := New(ctx, st, func(ctx context.Context, appID string) (string, bool, error) {
		site, err := svc.SiteByID(ctx, appID)
		if err != nil {
			return "", false, err
		}
		return site.App.OrgID, site.App.LogsEnabled, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(func(k string) string { return map[string]string{"DATA_DIR": dir}[k] })
	if err != nil {
		t.Fatal(err)
	}
	core := api.New(cfg, st)
	core.Mount(apps.NewAPI(svc, nil).Routes()...)
	core.Mount(logs.Routes(core.Resolve)...)
	h := &harness{t: t, ctx: ctx, st: st, apps: svc, logs: logs, core: httptest.NewServer(core.Handler()), tokens: map[string]string{}}
	t.Cleanup(h.core.Close)
	for i, u := range []string{"usr_a", "usr_b"} {
		tok := auth.NewToken()
		if _, err := st.Write(ctx, func(tx store.Tx) error {
			return store.CreateSession(ctx, tx, &store.Session{ID: auth.HashToken(tok), UserID: u, ActiveOrgID: fmt.Sprintf("org_%d", i+1),
				CreatedAt: now, ExpiresAt: now + time.Hour.Milliseconds(), LastSeenAt: now}, "", "")
		}); err != nil {
			t.Fatal(err)
		}
		h.tokens[u] = tok
	}
	return h
}

func (h *harness) req(user, method, path string, body any) *http.Request {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.core.URL+api.Prefix+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(api.CSRFHeader, "1")
	req.AddCookie(&http.Cookie{Name: "hoard_session", Value: h.tokens[user]})
	return req
}

func (h *harness) api(user, method, path string, body any, want int) map[string]any {
	h.t.Helper()
	res, err := http.DefaultClient.Do(h.req(user, method, path, body))
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != want {
		h.t.Fatalf("%s %s as %s: %d (want %d) %v", method, path, user, res.StatusCode, want, out)
	}
	return out
}

type listResp struct {
	Entries     []Entry `json:"entries"`
	HasMore     bool    `json:"hasMore"`
	LogsEnabled bool    `json:"logsEnabled"`
}

func (h *harness) list(user, appID, query string) listResp {
	h.t.Helper()
	res, err := http.DefaultClient.Do(h.req(user, "GET", "/apps/"+appID+"/logs?"+query, nil))
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		h.t.Fatalf("list logs: %d %s", res.StatusCode, b)
	}
	var out listResp
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) newApp(org, label string) string {
	h.t.Helper()
	a, _, err := h.apps.Create(h.ctx, org, "x", label, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return a.ID
}

func drivers(t *testing.T, fn func(t *testing.T, h *harness)) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { fn(t, newHarness(t, d)) })
	}
}

func TestOptInAndAttribution(t *testing.T) {
	drivers(t, func(t *testing.T, h *harness) {
		app := h.newApp("org_1", "todo")
		// Off by default: lines are dropped.
		h.logs.Console(h.ctx, Line{AppID: app, RequestID: "r0", Level: LevelInfo, Message: "ignored"})
		if got := h.list("usr_a", app, ""); len(got.Entries) != 0 || got.LogsEnabled {
			t.Fatalf("logs off: %+v", got)
		}

		h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": true}, http.StatusOK)
		start := time.Now()
		h.logs.Console(h.ctx, Line{AppID: app, DeploymentID: "dep_1", RequestID: "r1", Level: LevelInfo, Message: "hello"})
		h.logs.Console(h.ctx, Line{AppID: app, DeploymentID: "dep_1", RequestID: "r1", Level: LevelError, Message: "boom"})
		h.logs.Console(h.ctx, Line{AppID: app, DeploymentID: "dep_1", Level: "Weird", Message: "top level"})
		h.logs.Request(RequestRecord{AppID: app, OrgID: "org_1", DeploymentID: "dep_1", RequestID: "r1", Method: "POST",
			Path: "/api/x", Status: 500, Start: start, WallMs: 12, Outcome: OutcomeException, Message: "Uncaught exception: boom"})
		h.logs.Request(RequestRecord{AppID: app, OrgID: "org_1", DeploymentID: "dep_1", RequestID: "r2", Method: "GET",
			Path: "/api/y", Status: 200, Start: start, WallMs: 3})

		got := h.list("usr_a", app, "")
		if !got.LogsEnabled || len(got.Entries) != 5 {
			t.Fatalf("entries: %+v", got)
		}
		for i, e := range got.Entries {
			if e.AppID != app || e.DeploymentID != "dep_1" || (i > 0 && e.ID <= got.Entries[i-1].ID) {
				t.Fatalf("entry %d: %+v", i, e)
			}
		}
		if e := got.Entries[2]; e.Level != LevelInfo || e.RequestID != "" {
			t.Fatalf("unknown level / no request: %+v", e)
		}
		req := got.Entries[3]
		if req.Kind != KindRequest || req.Outcome != OutcomeException || req.Level != LevelError || req.Status != 500 ||
			req.WallMs != 12 || req.Method != "POST" || req.Path != "/api/x" || req.Message == "" {
			t.Fatalf("request record: %+v", req)
		}
		if ok := got.Entries[4]; ok.Outcome != OutcomeOK || ok.Level != LevelInfo {
			t.Fatalf("ok record: %+v", ok)
		}

		if got := h.list("usr_a", app, "level=error"); len(got.Entries) != 2 {
			t.Fatalf("level=error: %+v", got.Entries)
		}
		if got := h.list("usr_a", app, "requestId=r1"); len(got.Entries) != 3 {
			t.Fatalf("requestId=r1: %+v", got.Entries)
		}
		if got := h.list("usr_a", app, "kind=request&limit=1"); len(got.Entries) != 1 || !got.HasMore || got.Entries[0].RequestID != "r2" {
			t.Fatalf("kind=request&limit=1: %+v", got)
		}
		first := h.list("usr_a", app, "").Entries[0].ID
		if got := h.list("usr_a", app, fmt.Sprintf("after=%d&limit=2", first)); len(got.Entries) != 2 || got.Entries[0].ID != first+1 || !got.HasMore {
			t.Fatalf("after cursor: %+v", got)
		}
		if got := h.list("usr_a", app, "since=1h"); len(got.Entries) != 5 {
			t.Fatalf("since=1h: %d", len(got.Entries))
		}
		if got := h.list("usr_a", app, "since="+url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))); len(got.Entries) != 0 {
			t.Fatalf("since future: %d", len(got.Entries))
		}
		h.api("usr_a", "GET", "/apps/"+app+"/logs?level=loud", nil, http.StatusBadRequest)

		// The toggle is on the live apps row too (REST mirrors it).
		a := h.api("usr_a", "GET", "/apps/"+app, nil, http.StatusOK)["app"].(map[string]any)
		if a["logsEnabled"] != true {
			t.Fatalf("app row: %v", a)
		}

		// Clear, then turning logs off stops recording.
		if out := h.api("usr_a", "DELETE", "/apps/"+app+"/logs", nil, http.StatusOK); out["deleted"] != float64(5) {
			t.Fatalf("clear: %v", out)
		}
		h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": false}, http.StatusOK)
		h.logs.Console(h.ctx, Line{AppID: app, RequestID: "r3", Message: "off again"})
		if got := h.list("usr_a", app, ""); len(got.Entries) != 0 {
			t.Fatalf("after off: %+v", got.Entries)
		}
	})
}

func TestCaps(t *testing.T) {
	drivers(t, func(t *testing.T, h *harness) {
		app := h.newApp("org_1", "todo")
		h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": true}, http.StatusOK)
		h.logs.Console(h.ctx, Line{AppID: app, RequestID: "big", Message: strings.Repeat("é", MaxMessageBytes)})
		for i := 0; i < 300; i++ {
			h.logs.Console(h.ctx, Line{AppID: app, RequestID: "loop", Message: fmt.Sprint(i)})
			h.logs.Console(h.ctx, Line{AppID: app, Message: fmt.Sprint("boot ", i)})
		}
		big := h.list("usr_a", app, "requestId=big").Entries[0].Message
		if len(big) > MaxMessageBytes+len("… [truncated]") || !strings.HasSuffix(big, "… [truncated]") || !strings.HasPrefix(big, "éé") {
			t.Fatalf("truncated message: %d bytes, suffix %q", len(big), big[len(big)-20:])
		}
		if n := len(h.list("usr_a", app, "requestId=loop&limit=1000").Entries); n != MaxLinesPerRequest+slack {
			t.Fatalf("lines per request: %d", n)
		}
		all := h.list("usr_a", app, "limit=1000").Entries
		boot := 0
		for _, e := range all {
			if e.RequestID == "" {
				boot++
			}
		}
		if boot != MaxLinesPerRequest+slack {
			t.Fatalf("lines outside requests: %d", boot)
		}
		// The window resets after a minute.
		h.logs.mu.Lock()
		h.logs.linesAt = h.logs.linesAt.Add(-2 * time.Minute)
		h.logs.mu.Unlock()
		h.logs.Console(h.ctx, Line{AppID: app, Message: "next minute"}) // rotates: prev still counts
		h.logs.mu.Lock()
		h.logs.linesAt = h.logs.linesAt.Add(-2 * time.Minute)
		h.logs.mu.Unlock()
		h.logs.Console(h.ctx, Line{AppID: app, Message: "two minutes later"})
		if got := h.list("usr_a", app, "limit=3").Entries; got[len(got)-1].Message != "two minutes later" {
			t.Fatalf("window reset: %+v", got)
		}
	})
}

func TestRetention(t *testing.T) {
	drivers(t, func(t *testing.T, h *harness) {
		app := h.newApp("org_1", "todo")
		other := h.newApp("org_1", "other")
		for _, a := range []string{app, other} {
			h.api("usr_a", "PATCH", "/apps/"+a, map[string]any{"logsEnabled": true}, http.StatusOK)
		}
		h.logs.KeepPerApp = 5
		old := time.Now().Add(-4 * 24 * time.Hour).UnixMilli()
		h.logs.Console(h.ctx, Line{AppID: other, Message: "ancient", TS: old})
		h.logs.Console(h.ctx, Line{AppID: other, Message: "recent"})
		for i := 0; i < 12; i++ {
			h.logs.Console(h.ctx, Line{AppID: app, RequestID: fmt.Sprint("r", i), Message: fmt.Sprint(i)})
		}
		changed := h.st.Changed()
		if err := h.logs.Flush(h.ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case <-changed:
			t.Fatal("flushing logs woke the sync feed")
		default:
		}
		if err := h.logs.Prune(h.ctx); err != nil {
			t.Fatal(err)
		}
		got := h.list("usr_a", app, "").Entries
		if len(got) != 5 || got[0].Message != "7" || got[4].Message != "11" {
			t.Fatalf("ring: %+v", got)
		}
		if got := h.list("usr_a", other, "").Entries; len(got) != 1 || got[0].Message != "recent" {
			t.Fatalf("age: %+v", got)
		}

		// A deleted app's lines (even ones flushed after the delete) go.
		h.logs.Console(h.ctx, Line{AppID: app, Message: "last words"})
		if err := h.logs.Flush(h.ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := h.apps.Delete(h.ctx, "org_1", app); err != nil {
			t.Fatal(err)
		}
		h.logs.mu.Lock()
		h.logs.pending = append(h.logs.pending, Entry{ID: 999999, AppID: app, OrgID: "org_1", Kind: KindLog, Level: LevelInfo, TS: time.Now().UnixMilli()})
		h.logs.mu.Unlock()
		if err := h.logs.Flush(h.ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.logs.Prune(h.ctx); err != nil {
			t.Fatal(err)
		}
		var n int
		h.st.DB().QueryRow(`SELECT count(*) FROM fn_logs WHERE app_id = ?`, app).Scan(&n)
		if n != 0 {
			t.Fatalf("deleted app keeps %d lines", n)
		}
	})
}

func TestOrgScoping(t *testing.T) {
	drivers(t, func(t *testing.T, h *harness) {
		app := h.newApp("org_1", "todo")
		h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": true}, http.StatusOK)
		h.logs.Console(h.ctx, Line{AppID: app, Message: "secret"})
		for _, c := range []struct{ method, path string }{
			{"GET", "/apps/" + app + "/logs"},
			{"GET", "/apps/" + app + "/logs?follow=1"},
			{"DELETE", "/apps/" + app + "/logs"},
			{"PATCH", "/apps/" + app},
		} {
			var body any
			if c.method == "PATCH" {
				body = map[string]any{"logsEnabled": false}
			}
			h.api("usr_b", c.method, c.path, body, http.StatusNotFound)
		}
		res, err := http.Get(h.core.URL + api.Prefix + "/apps/" + app + "/logs")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous: %d", res.StatusCode)
		}
		if got := h.list("usr_a", app, ""); len(got.Entries) != 1 {
			t.Fatalf("owner: %+v", got)
		}
	})
}

// sseEvent is one parsed server-sent event (or a comment, as event ":").
type sseEvent struct {
	event, id, data string
}

func readSSE(t *testing.T, body io.Reader) <-chan sseEvent {
	ch := make(chan sseEvent, 64)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if ev.event != "" {
					ch <- ev
				}
				ev = sseEvent{}
			case strings.HasPrefix(line, ":"):
				ch <- sseEvent{event: ":"}
			case strings.HasPrefix(line, "event: "):
				ev.event = line[7:]
			case strings.HasPrefix(line, "id: "):
				ev.id = line[4:]
			case strings.HasPrefix(line, "data: "):
				ev.data = line[6:]
			}
		}
	}()
	return ch
}

func next(t *testing.T, ch <-chan sseEvent, want string, within time.Duration) sseEvent {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed waiting for %q", want)
			}
			if ev.event == want {
				return ev
			}
			if want != ":" && ev.event == ":" {
				continue
			}
			if ev.event != want {
				t.Fatalf("got %q (%s) waiting for %q", ev.event, ev.data, want)
			}
		case <-deadline:
			t.Fatalf("no %q within %s", want, within)
		}
	}
}

func TestFollow(t *testing.T) {
	drivers(t, func(t *testing.T, h *harness) {
		app := h.newApp("org_1", "todo")
		h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": true}, http.StatusOK)
		h.logs.Heartbeat = 50 * time.Millisecond
		h.logs.Console(h.ctx, Line{AppID: app, Message: "old 1"})
		h.logs.Console(h.ctx, Line{AppID: app, Message: "old 2"})

		ctx, cancel := context.WithCancel(h.ctx)
		defer cancel()
		req := h.req("usr_a", "GET", "/apps/"+app+"/logs?follow=1&limit=1&level=info", nil).WithContext(ctx)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
			t.Fatalf("content type %q", ct)
		}
		ch := readSSE(t, res.Body)
		backlog := next(t, ch, "entry", time.Second)
		var e Entry
		json.Unmarshal([]byte(backlog.data), &e)
		if e.Message != "old 2" || backlog.id != fmt.Sprint(e.ID) {
			t.Fatalf("backlog: %+v id %s", e, backlog.id)
		}
		if ready := next(t, ch, "ready", time.Second); !strings.Contains(ready.data, `"logsEnabled":true`) {
			t.Fatalf("ready: %s", ready.data)
		}

		// Live: shown at record time, before any flush; filtered by level.
		h.logs.Console(h.ctx, Line{AppID: app, Level: LevelDebug, Message: "too quiet"})
		h.logs.Console(h.ctx, Line{AppID: app, RequestID: "r9", Level: LevelWarn, Message: "live line"})
		live := next(t, ch, "entry", time.Second)
		json.Unmarshal([]byte(live.data), &e)
		if e.Message != "live line" || e.RequestID != "r9" {
			t.Fatalf("live: %+v", e)
		}
		next(t, ch, ":", time.Second) // heartbeat

		// Another app's lines never reach this tail.
		other := h.newApp("org_1", "other")
		h.api("usr_a", "PATCH", "/apps/"+other, map[string]any{"logsEnabled": true}, http.StatusOK)
		h.logs.Console(h.ctx, Line{AppID: other, Message: "not mine"})
		h.logs.Console(h.ctx, Line{AppID: app, Message: "mine"})
		json.Unmarshal([]byte(next(t, ch, "entry", time.Second).data), &e)
		if e.Message != "mine" {
			t.Fatalf("cross-app: %+v", e)
		}

		// Signing out ends the tail at the next heartbeat.
		if _, err := h.st.Write(h.ctx, func(tx store.Tx) error {
			return store.DeleteSession(h.ctx, tx, auth.HashToken(h.tokens["usr_a"]))
		}); err != nil {
			t.Fatal(err)
		}
		if end := next(t, ch, "end", time.Second); !strings.Contains(end.data, "scope") {
			t.Fatalf("end: %s", end.data)
		}
	})
}

func TestFollowResumesAfterLastEventID(t *testing.T) {
	h := newHarness(t, db.DriverSQLite)
	app := h.newApp("org_1", "todo")
	h.api("usr_a", "PATCH", "/apps/"+app, map[string]any{"logsEnabled": true}, http.StatusOK)
	for i := 0; i < 4; i++ {
		h.logs.Console(h.ctx, Line{AppID: app, Message: fmt.Sprint("m", i)})
	}
	first := h.list("usr_a", app, "").Entries[0].ID
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	req := h.req("usr_a", "GET", "/apps/"+app+"/logs?follow=1&limit=0", nil).WithContext(ctx)
	req.Header.Set("Last-Event-ID", fmt.Sprint(first+1))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	ch := readSSE(t, res.Body)
	var got []string
	for i := 0; i < 2; i++ {
		var e Entry
		json.Unmarshal([]byte(next(t, ch, "entry", time.Second).data), &e)
		got = append(got, e.Message)
	}
	if strings.Join(got, ",") != "m2,m3" {
		t.Fatalf("resume: %v", got)
	}
	next(t, ch, "ready", time.Second)
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]int64{
		"":                     0,
		"1700000000000":        1700000000000,
		"10m":                  now.Add(-10 * time.Minute).UnixMilli(),
		"3d":                   now.Add(-72 * time.Hour).UnixMilli(),
		"2026-12-01T00:00:00Z": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
	} {
		got, err := parseSince(in, now)
		if err != nil || got != want {
			t.Errorf("parseSince(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := parseSince("yesterday", now); err == nil {
		t.Error("parseSince(yesterday) should fail")
	}
}
