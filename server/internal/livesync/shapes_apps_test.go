package livesync

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

// The data-plane shapes must keep each org to its own apps, deployments and
// usage, in snapshots and in the tail, on both drivers.
func TestAppShapesScope(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { appShapesScope(t, d) })
	}
}

func appShapesScope(t *testing.T, driver string) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	env := Env{Now: func() time.Time { return now }, AppURL: func(l, o string) string { return "http://" + l + "." + o + ".apps.test/" }}
	f := New(st, AppShapes(env)...)

	exec := func(q string, args ...any) int64 {
		t.Helper()
		txid, err := st.Write(ctx, func(tx store.Tx) error {
			_, err := tx.ExecContext(ctx, q, args...)
			return err
		})
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return txid
	}
	exec(`INSERT INTO orgs (id, slug, name, created_by, created_at, updated_at) VALUES ('o1', 'acme', 'Acme', 'u', 1, 1)`)
	for _, a := range [][2]string{{"a1", "o1"}, {"a2", "o1"}, {"b1", "o2"}} {
		exec(`INSERT INTO apps (id, org_id, label, name, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, 'u', 1, 1)`,
			a[0], a[1], "l"+a[0], a[0])
	}
	for _, dep := range [][3]string{{"d1", "a1", "o1"}, {"d2", "a1", "o1"}, {"e1", "b1", "o2"}} {
		exec(`INSERT INTO deployments (id, app_id, org_id, created_by, created_at, file_count, size) VALUES (?, ?, ?, 'u', 5, 2, 300)`,
			dep[0], dep[1], dep[2])
	}
	exec(`UPDATE apps SET active_deployment_id = 'd2' WHERE id = 'a1'`)
	exec(`INSERT INTO usage_daily (org_id, app_id, day, requests) VALUES ('o1', 'a1', '2026-12-02', 7), ('o1', 'a1', '2026-10-01', 1),
		('o2', 'b1', '2026-12-02', 9)`)
	start, err := head(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}

	o1 := Scope{Kind: KindOrg, UserID: "u", OrgID: "o1", Role: "member"}
	o2 := Scope{Kind: KindOrg, UserID: "v", OrgID: "o2", Role: "member"}
	snap := func(shape string, s Scope) map[string]any {
		t.Helper()
		rows, err := f.shapes[shape].Load(ctx, conn, s, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]any{}
		for _, r := range rows {
			out[r.Key] = r.Value
		}
		return out
	}
	tail := func(shape string, s Scope, from int64, sent map[string]bool) []changeEvent {
		t.Helper()
		_, evs, err := f.catchUp(ctx, f.shapes[shape], s, from, sent)
		if err != nil {
			t.Fatal(err)
		}
		return evs
	}

	// Snapshots.
	apps := snap("apps", o1)
	if len(apps) != 2 || apps["b1"] != nil {
		t.Fatalf("o1 apps: %v", apps)
	}
	a1 := apps["a1"].(appRow)
	if a1.URL != "http://la1.acme.apps.test/" || a1.ActiveDeployment == nil || a1.ActiveDeployment.ID != "d2" ||
		a1.ActiveDeployment.Size != 300 || a1.Today.Requests != 7 || string(a1.AccessPolicy) != `{"mode":"public"}` {
		t.Fatalf("a1 row: %+v", a1)
	}
	if deps := snap("deployments", o2); len(deps) != 1 || deps["e1"] == nil {
		t.Fatalf("o2 deployments: %v", deps)
	}
	usage := snap("usage_daily", o1)
	if len(usage) != 1 || usage["a1/2026-12-02"].(usageDailyRow).Requests != 7 {
		t.Fatalf("o1 usage (window, org): %v", usage)
	}
	if all := snap("admin_apps", Scope{Kind: KindPlatform, UserID: "admin"}); len(all) != 3 || all["b1"].(appRow).Today.Requests != 9 {
		t.Fatalf("admin_apps: %v", all)
	}

	// Tail: a metering publish, a prune and a delete in org o1.
	exec(`UPDATE usage_daily SET requests = 8 WHERE app_id = 'a1' AND day = '2026-12-02'`) // not logged
	exec(`UPDATE usage_daily SET published_at = 1 WHERE app_id = 'a1' AND day = '2026-12-02'`)
	exec(`UPDATE deployments SET status = 'pruned' WHERE id = 'd1'`)
	exec(`DELETE FROM apps WHERE id = 'a2'`)

	evs := tail("usage_daily", o1, start, map[string]bool{})
	if len(evs) != 1 || evs[0].Key != "a1/2026-12-02" || evs[0].Value.(usageDailyRow).Requests != 8 {
		t.Fatalf("o1 usage tail: %+v", evs)
	}
	evs = tail("apps", o1, start, map[string]bool{})
	if len(evs) != 2 || evs[0].Key != "a1" || evs[0].Value.(appRow).Today.Requests != 8 || evs[1].Op != "delete" || evs[1].Key != "a2" {
		t.Fatalf("o1 apps tail: %+v", evs)
	}
	evs = tail("deployments", o1, start, map[string]bool{})
	if len(evs) != 1 || evs[0].Op != "delete" || evs[0].Key != "d1" {
		t.Fatalf("pruned deployment must leave the shape: %+v", evs)
	}
	for _, shape := range []string{"apps", "deployments", "usage_daily"} {
		if evs := tail(shape, o2, start, map[string]bool{}); len(evs) != 0 {
			t.Fatalf("o2 %s saw o1 changes: %+v", shape, evs)
		}
	}
	evs = tail("admin_apps", Scope{Kind: KindPlatform, UserID: "admin"}, start, map[string]bool{})
	if b, _ := json.Marshal(evs); len(evs) != 2 || evs[0].Key != "a1" || evs[1].Op != "delete" {
		t.Fatalf("admin_apps tail: %s", b)
	}

	// admin_apps is for platform admins on a session only.
	for _, p := range []*auth.Principal{
		{UserID: "u", OrgID: "o1", Role: "admin", Via: auth.ViaSession},
		{UserID: "u", PlatformAdmin: true, OrgID: "o1", Role: "admin", Via: auth.ViaAPIKey},
	} {
		if _, err := authorize(f.shapes["admin_apps"].Kind, p); err == nil {
			t.Fatalf("admin_apps authorized %+v", p)
		}
	}
	if _, err := authorize(f.shapes["admin_apps"].Kind, &auth.Principal{UserID: "u", PlatformAdmin: true, Via: auth.ViaSession}); err != nil {
		t.Fatal(err)
	}
}
