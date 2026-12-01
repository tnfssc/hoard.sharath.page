package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/config"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/livesync"
	"hoard.sharath.page/server/internal/store"
)

func newSyncServer(t *testing.T, driver string) (*httptest.Server, *Server) {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.Open(context.Background(), driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"BASE_URL": "http://hoard.test"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, store.New(conn))
	s.limiter = newLimiter(1000, time.Minute)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return srv, s
}

type sseEvent struct {
	Name string
	ID   string
	Data map[string]any
}

type sseStream struct {
	t      *testing.T
	status int
	events chan sseEvent
	cancel context.CancelFunc
}

// live opens /sync/{shape}?offset=N&live=1 (plus extra query) and parses
// events in the background until the stream ends or the test does.
func (c *client) live(shape string, offset float64, extra string) *sseStream {
	c.t.Helper()
	return c.sse(fmt.Sprintf("/sync/%s?live=1&offset=%d%s", shape, int64(offset), extra))
}

// sse opens an event stream at path (under the API prefix).
func (c *client) sse(path string) *sseStream {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", c.base+path, nil)
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		cancel()
		c.t.Fatal(err)
	}
	s := &sseStream{t: c.t, status: res.StatusCode, events: make(chan sseEvent, 1024), cancel: cancel}
	c.t.Cleanup(cancel)
	go func() {
		defer res.Body.Close()
		defer close(s.events)
		sc := bufio.NewScanner(res.Body)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if ev.Name != "" {
					s.events <- ev
				}
				ev = sseEvent{}
			case strings.HasPrefix(line, "event: "):
				ev.Name = line[7:]
			case strings.HasPrefix(line, "id: "):
				ev.ID = line[4:]
			case strings.HasPrefix(line, "data: "):
				_ = json.Unmarshal([]byte(line[6:]), &ev.Data)
			}
		}
	}()
	return s
}

// until collects events until pred matches one, failing after a timeout.
func (s *sseStream) until(pred func(sseEvent) bool) []sseEvent {
	s.t.Helper()
	var got []sseEvent
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-s.events:
			if !ok {
				s.t.Fatalf("stream ended; got %v", got)
			}
			got = append(got, ev)
			if pred(ev) {
				return got
			}
		case <-deadline:
			s.t.Fatalf("timed out; got %v", got)
		}
	}
}

// upTo waits for an up-to-date event at or past offset.
func (s *sseStream) upTo(offset float64) []sseEvent {
	s.t.Helper()
	return s.until(func(ev sseEvent) bool {
		return ev.Name == "up-to-date" && ev.Data["offset"].(float64) >= offset
	})
}

func isEvent(name string) func(sseEvent) bool {
	return func(ev sseEvent) bool { return ev.Name == name }
}

func txid(out map[string]any) float64 { return out["txid"].(float64) }

func rowsOf(out map[string]any) []map[string]any {
	var rows []map[string]any
	for _, r := range out["rows"].([]any) {
		rows = append(rows, r.(map[string]any))
	}
	return rows
}

func changes(evs []sseEvent) []map[string]any {
	var out []map[string]any
	for _, ev := range evs {
		if ev.Name == "change" {
			out = append(out, ev.Data)
		}
	}
	return out
}

func TestSync(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) {
			t.Run("scope", func(t *testing.T) { syncScope(t, d) })
			t.Run("ordering", func(t *testing.T) { syncOrdering(t, d) })
			t.Run("heartbeat", func(t *testing.T) { syncHeartbeat(t, d) })
			t.Run("compaction", func(t *testing.T) { syncCompaction(t, d) })
		})
	}
}

func signUp(t *testing.T, srv *httptest.Server, name string) (*client, string) {
	c := newClient(t, srv)
	out := c.must(201, "POST", "/auth/sign-up", map[string]string{"name": name, "email": strings.ToLower(name) + "@x.io", "password": "password1"})
	return c, str(out, "user", "id")
}

func syncScope(t *testing.T, driver string) {
	srv, _ := newSyncServer(t, driver)
	alice, _ := signUp(t, srv, "Alice") // platform admin
	bob, bobID := signUp(t, srv, "Bob")
	carol, carolID := signUp(t, srv, "Carol")
	orgA := str(alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme"}), "org", "id")
	orgB := str(bob.must(201, "POST", "/orgs", map[string]string{"name": "Bobco"}), "org", "id")

	// Unknown shape, bad offset, no org, anonymous.
	alice.must(404, "GET", "/sync/nope", nil)
	alice.must(400, "GET", "/sync/members?live=1&offset=x", nil)
	if out := carol.must(409, "GET", "/sync/members", nil); errCode(out) != "no_active_org" {
		t.Fatalf("no org: %v", out)
	}
	newClient(t, srv).must(401, "GET", "/sync/my_orgs", nil)

	// Admin shapes: platform admins on a session only.
	for _, shape := range []string{"admin_users", "admin_orgs", "admin_org_quotas", "admin_apps"} {
		bob.must(403, "GET", "/sync/"+shape, nil)
		if s := bob.live(shape, 0, ""); s.status != 403 {
			t.Fatalf("%s live for non-admin: %d", shape, s.status)
		}
		alice.must(200, "GET", "/sync/"+shape, nil)
	}
	aliceKey := str(alice.must(201, "POST", "/org/api-keys", map[string]string{"name": "ci"}), "key")
	agent := newClient(t, srv)
	agent.bearer, agent.noCSRF = aliceKey, true
	agent.must(403, "GET", "/sync/admin_users", nil)
	// Invitations are for org admins only, like the REST list.
	bob.must(200, "GET", "/sync/invitations", nil)

	// Snapshots hold only the caller's org.
	snapA := alice.must(200, "GET", "/sync/members", nil)
	if rows := rowsOf(snapA); len(rows) != 1 || rows[0]["orgId"] != orgA || rows[0]["email"] != "alice@x.io" {
		t.Fatalf("alice members snapshot: %v", rows)
	}
	snapB := bob.must(200, "GET", "/sync/api_keys", nil)
	if len(rowsOf(snapB)) != 0 {
		t.Fatalf("bob sees foreign keys: %v", snapB)
	}
	// The API key reads its own org's shapes.
	if rows := rowsOf(agent.must(200, "GET", "/sync/api_keys", nil)); len(rows) != 1 || rows[0]["orgId"] != orgA {
		t.Fatalf("key api_keys: %v", rows)
	}

	// Streams: org A changes never reach bob (org B), and vice versa.
	aMembers := alice.live("members", snapA["offset"].(float64), "&scope="+str(snapA, "scope"))
	invSnap := alice.must(200, "GET", "/sync/invitations", nil)
	aInv := alice.live("invitations", invSnap["offset"].(float64), "")
	bKeys := bob.live("api_keys", snapB["offset"].(float64), "")
	bOrgs := bob.live("my_orgs", bob.must(200, "GET", "/sync/my_orgs", nil)["offset"].(float64), "")
	aMembers.upTo(0)
	aInv.upTo(0)
	bKeys.upTo(0)
	bOrgs.upTo(0)

	inv := alice.must(201, "POST", "/org/invitations", map[string]string{"email": "carol@x.io"})
	invID := str(inv, "invitation", "id")
	alice.must(200, "PATCH", "/org", map[string]string{"name": "Acme 2"}) // bob isn't a member: no event, no leaked id
	ka := alice.must(201, "POST", "/org/api-keys", map[string]string{"name": "a2"})
	kb := bob.must(201, "POST", "/org/api-keys", map[string]string{"name": "b1"})

	evs := aInv.upTo(txid(inv))
	if ch := changes(evs); len(ch) != 1 || ch[0]["op"] != "upsert" || ch[0]["key"] != invID ||
		!strings.HasPrefix(ch[0]["value"].(map[string]any)["url"].(string), "http://hoard.test/invite/") {
		t.Fatalf("invitation upsert: %v", evs)
	}
	evs = bKeys.upTo(txid(kb))
	for _, c := range changes(evs) {
		if c["value"].(map[string]any)["orgId"] != orgB {
			t.Fatalf("bob got foreign key row: %v", c)
		}
	}
	if len(changes(evs)) != 1 || strings.Contains(toJSON(evs), str(ka, "apiKey", "id")) {
		t.Fatalf("bob key stream: %v", evs)
	}
	if ch := changes(bOrgs.upTo(txid(kb))); len(ch) != 0 {
		t.Fatalf("bob my_orgs leaked: %v", ch)
	}

	// The stale-invites case: carol accepts, alice's pending list drops it live
	// and the members stream gains carol.
	acc := carol.must(200, "POST", "/invitations/"+invID+"/accept", nil)
	evs = aInv.upTo(txid(acc))
	if ch := changes(evs); len(ch) != 1 || ch[0]["op"] != "delete" || ch[0]["key"] != invID {
		t.Fatalf("accepted invite not deleted: %v", evs)
	}
	evs = aMembers.upTo(txid(acc))
	if ch := changes(evs); len(ch) != 1 || ch[0]["value"].(map[string]any)["userId"] != carolID ||
		ch[0]["value"].(map[string]any)["name"] != "Carol" {
		t.Fatalf("carol not streamed: %v", evs)
	}

	// Bob joins A: his my_orgs gains it (user scope follows his memberships).
	inv2 := alice.must(201, "POST", "/org/invitations", map[string]string{"email": "bob@x.io"})
	acc2 := bob.must(200, "POST", "/invitations/"+str(inv2, "invitation", "id")+"/accept", nil)
	evs = bOrgs.until(func(ev sseEvent) bool { return ev.Name == "change" })
	if ch := changes(evs); ch[0]["key"] != orgA || ch[0]["value"].(map[string]any)["name"] != "Acme 2" {
		t.Fatalf("bob my_orgs join: %v", evs)
	}
	// Accepting switched bob's active org: his org-B stream must refetch.
	bKeys.until(isEvent("must-refetch"))
	// my_orgs is user-scoped: an org switch doesn't restart it.
	bOrgs.upTo(txid(acc2))

	// A role change restarts the member's org streams.
	cSnap := carol.must(200, "GET", "/sync/members", nil)
	cMembers := carol.live("members", cSnap["offset"].(float64), "&scope="+str(cSnap, "scope"))
	cMembers.upTo(0)
	alice.must(200, "PATCH", "/org/members/"+carolID, map[string]string{"role": "admin"})
	cMembers.until(isEvent("must-refetch"))
	// Alice's stream sees the role as a row update, not a restart.
	aMembers.until(func(ev sseEvent) bool {
		v, _ := ev.Data["value"].(map[string]any)
		return ev.Name == "change" && v["userId"] == carolID && v["role"] == "admin"
	})
	// A snapshot scope token from before the change is refused.
	if ev := carol.live("members", cSnap["offset"].(float64), "&scope="+str(cSnap, "scope")).until(isEvent("must-refetch")); ev == nil {
		t.Fatal("stale scope accepted")
	}

	// Removal: alice's stream gets a delete; bob's my_orgs drops org A.
	bOrgs.upTo(0)
	rm := alice.must(200, "DELETE", "/org/members/"+bobID, nil)
	evs = aMembers.upTo(txid(rm))
	if ch := changes(evs); len(ch) == 0 || ch[len(ch)-1]["op"] != "delete" {
		t.Fatalf("member removal: %v", evs)
	}
	evs = bOrgs.upTo(txid(rm))
	if ch := changes(evs); len(ch) != 1 || ch[0]["op"] != "delete" || ch[0]["key"] != orgA {
		t.Fatalf("bob my_orgs removal: %v", evs)
	}

	// Sign-out ends the session's streams.
	alice.must(200, "POST", "/auth/sign-out", nil)
	aMembers.until(isEvent("must-refetch"))
}

// syncOrdering races writes against snapshot + stream start: every row
// written must arrive through the snapshot or the stream.
func syncOrdering(t *testing.T, driver string) {
	srv, _ := newSyncServer(t, driver)
	alice, _ := signUp(t, srv, "Alice")
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme"})

	const n = 60
	var mu sync.Mutex
	written := map[string]bool{}
	var last float64
	done := make(chan struct{})
	go func() {
		defer close(done)
		w := newClient(t, srv)
		w.http.Jar = alice.http.Jar
		for i := range n {
			_, out := w.do("POST", "/org/api-keys", map[string]string{"name": fmt.Sprint("k", i)})
			mu.Lock()
			written[str(out, "apiKey", "id")] = true
			last = max(last, out["txid"].(float64))
			mu.Unlock()
		}
	}()
	time.Sleep(5 * time.Millisecond)
	snap := alice.must(200, "GET", "/sync/api_keys", nil)
	seen := map[string]bool{}
	for _, r := range rowsOf(snap) {
		seen[r["id"].(string)] = true
	}
	t.Logf("snapshot raced %d of %d writes", len(seen), n)
	s := alice.live("api_keys", snap["offset"].(float64), "&scope="+str(snap, "scope"))
	<-done
	for _, c := range changes(s.upTo(last)) {
		seen[c["key"].(string)] = true
	}
	for id := range written {
		if !seen[id] {
			t.Fatalf("lost %s (snapshot had %d rows, wrote %d)", id, len(rowsOf(snap)), n)
		}
	}
	if len(seen) != n { // alice has no other keys
		t.Fatalf("saw %d keys, wrote %d", len(seen), n)
	}
}

func syncHeartbeat(t *testing.T, driver string) {
	srv, s := newSyncServer(t, driver)
	s.Sync().Heartbeat = 30 * time.Millisecond
	alice, _ := signUp(t, srv, "Alice")
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme"})
	snap := alice.must(200, "GET", "/sync/members", nil)
	st := alice.live("members", snap["offset"].(float64), "")
	beats := 0
	st.until(func(ev sseEvent) bool {
		if ev.Name == "up-to-date" {
			beats++
		}
		return beats >= 3
	})
}

func syncCompaction(t *testing.T, driver string) {
	srv, s := newSyncServer(t, driver)
	alice, _ := signUp(t, srv, "Alice")
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme"})
	snap := alice.must(200, "GET", "/sync/api_keys", nil)
	old := snap["offset"].(float64)
	stream := alice.live("api_keys", old, "")
	stream.upTo(old)
	var tx float64
	for i := range 3 {
		tx = txid(alice.must(201, "POST", "/org/api-keys", map[string]string{"name": fmt.Sprint("k", i)}))
	}
	stream.upTo(tx)
	through, err := livesync.Compact(context.Background(), s.st, livesync.Retention{KeepFor: time.Hour, KeepRows: 1}, time.Now())
	if err != nil || through != int64(tx)-1 {
		t.Fatalf("compact through %d (head %v): %v", through, tx, err)
	}
	// A client behind the retained log must refetch; one at head carries on.
	alice.live("api_keys", old, "").until(isEvent("must-refetch"))
	cur := alice.live("api_keys", tx, "")
	cur.upTo(tx)
	tx2 := txid(alice.must(201, "POST", "/org/api-keys", map[string]string{"name": "after"}))
	if ch := changes(cur.upTo(tx2)); len(ch) != 1 {
		t.Fatalf("after compaction: %v", ch)
	}
	// Age-based: a checkpoint older than KeepFor cuts up to its head.
	if _, err := livesync.Compact(context.Background(), s.st, livesync.Retention{KeepFor: time.Hour, KeepRows: 1 << 40}, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// An offset ahead of the log (e.g. a reset database) refetches too.
	alice.live("api_keys", tx2+100, "").until(isEvent("must-refetch"))
}
