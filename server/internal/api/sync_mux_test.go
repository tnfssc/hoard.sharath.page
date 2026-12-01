package api

import (
	"fmt"
	"testing"

	"hoard.sharath.page/server/internal/db"
)

// One stream carries several shapes; each keeps its own scope rules.
func TestSyncMux(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { syncMux(t, d) })
	}
}

func syncMux(t *testing.T, driver string) {
	srv, _ := newSyncServer(t, driver)
	alice, _ := signUp(t, srv, "Alice")
	bob, bobID := signUp(t, srv, "Bob")
	alice.must(201, "POST", "/orgs", map[string]string{"name": "Acme"})
	inv := alice.must(201, "POST", "/org/invitations", map[string]string{"email": "bob@x.io"})
	bob.must(200, "POST", "/invitations/"+str(inv, "invitation", "id")+"/accept", nil)

	spec := func(c *client, shape string) string {
		snap := c.must(200, "GET", "/sync/"+shape, nil)
		return fmt.Sprintf("&s=%s:%d:%s", shape, int64(snap["offset"].(float64)), str(snap, "scope"))
	}
	newClient(t, srv).must(401, "GET", "/sync?live=1&s=members:0", nil)
	bob.must(400, "GET", "/sync?live=1", nil)
	bob.must(400, "GET", "/sync?live=1&s=members:x", nil)
	bob.must(400, "GET", "/sync?live=1&s=members:0&s=members:0", nil)
	bob.must(404, "GET", "/sync?live=1&s=nope:0", nil)

	// Bob (member) asks for members, my_orgs and invitations (admin-only):
	// invitations is refused in-stream, the others stream.
	b := bob.sse("/sync?live=1" + spec(bob, "members") + spec(bob, "my_orgs") + "&s=invitations:0")
	evs := b.until(isEvent("up-to-date"))
	if len(evs) != 2 || evs[0].Name != "must-refetch" || evs[0].Data["shape"] != "invitations" {
		t.Fatalf("denied shape: %v", evs)
	}

	// Alice's changes reach bob's stream tagged by shape.
	k := alice.must(201, "POST", "/org/api-keys", map[string]string{"name": "x"}) // api_keys: not subscribed
	ren := alice.must(200, "PATCH", "/org", map[string]string{"name": "Acme 2"})
	evs = b.upTo(txid(ren))
	for _, c := range changes(evs) {
		if c["shape"] != "my_orgs" || c["value"].(map[string]any)["name"] != "Acme 2" {
			t.Fatalf("unexpected change: %v (key txid %v)", c, txid(k))
		}
	}

	// Promotion: the org-scoped shape restarts, the user-scoped one stays.
	alice.must(200, "PATCH", "/org/members/"+bobID, map[string]string{"role": "admin"})
	evs = b.until(isEvent("must-refetch"))
	if last := evs[len(evs)-1]; last.Data["shape"] != "members" || last.Data["reason"] != "scope" {
		t.Fatalf("role change: %v", evs)
	}
	tx := txid(alice.must(200, "PATCH", "/org", map[string]string{"name": "Acme 3"}))
	evs = b.upTo(tx)
	if ch := changes(evs); len(ch) == 0 || ch[len(ch)-1]["shape"] != "my_orgs" {
		t.Fatalf("my_orgs after promotion: %v", evs)
	}
}
