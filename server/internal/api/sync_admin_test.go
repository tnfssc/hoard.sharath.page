package api

import (
	"testing"

	"hoard.sharath.page/server/internal/db"
)

func TestSyncAdminAndQuotaShapes(t *testing.T) {
	srv, _ := newSyncServer(t, db.DriverSQLite)
	alice, _ := signUp(t, srv, "Alice")
	bob, bobID := signUp(t, srv, "Bob")
	orgB := str(bob.must(201, "POST", "/orgs", map[string]string{"name": "Bobco"}), "org", "id")

	open := func(c *client, shape string) *sseStream {
		s := c.live(shape, c.must(200, "GET", "/sync/"+shape, nil)["offset"].(float64), "")
		s.upTo(0)
		return s
	}
	users, orgs, quotas := open(alice, "admin_users"), open(alice, "admin_orgs"), open(alice, "admin_org_quotas")
	bobQuota, bobUsage := open(bob, "org_quotas"), open(bob, "usage")

	ban := alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": true, "banReason": "spam"})
	ch := changes(users.upTo(txid(ban)))
	if len(ch) != 1 || ch[0]["key"] != bobID || ch[0]["value"].(map[string]any)["banReason"] != "spam" {
		t.Fatalf("ban row: %v", ch)
	}
	// Banning deletes bob's sessions: his streams end with must-refetch.
	bobQuota.until(isEvent("must-refetch"))
	bobUsage.until(isEvent("must-refetch"))
	alice.must(200, "PATCH", "/admin/users/"+bobID, map[string]any{"banned": false})
	bob.must(200, "POST", "/auth/sign-in", map[string]string{"email": "bob@x.io", "password": "password1"})
	bob.must(200, "PUT", "/me/active-org", map[string]string{"orgId": orgB})
	bobQuota = open(bob, "org_quotas")

	q := alice.must(200, "PUT", "/admin/orgs/"+orgB+"/quota", map[string]any{"storageBytes": 4096})
	for _, s := range []*sseStream{quotas, bobQuota} {
		ch := changes(s.upTo(txid(q)))
		last := ch[len(ch)-1]
		if last["key"] != orgB || last["value"].(map[string]any)["limits"].(map[string]any)["storageBytes"].(float64) != 4096 {
			t.Fatalf("quota row: %v", ch)
		}
	}
	inv := bob.must(201, "POST", "/org/invitations", map[string]string{"email": "alice@x.io"})
	acc := alice.must(200, "POST", "/invitations/"+str(inv, "invitation", "id")+"/accept", nil)
	ch = changes(orgs.upTo(txid(acc)))
	if v := ch[len(ch)-1]["value"].(map[string]any); v["id"] != orgB || v["members"].(float64) != 2 {
		t.Fatalf("admin_orgs member count: %v", ch)
	}
}
