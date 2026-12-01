package livesync

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

// connections follows the REST visibility rule: org connections plus your
// own, admins see every member's; no row ever carries the secret, and
// members don't learn other members' connection ids from the tail.
func TestConnectorShapes(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) { connectorShapes(t, d) })
	}
}

func connectorShapes(t *testing.T, driver string) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := store.New(conn)
	f := New(st, ConnectorShapes()...)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.Write(ctx, func(tx store.Tx) error {
			_, err := tx.ExecContext(ctx, q, args...)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ins := func(id, org, owner, name string) {
		exec(`INSERT INTO connections (id, org_id, owner_id, name, kind, base_url, config, secret, status, created_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'secret', 'https://api.example.com', '{"auth":{"type":"bearer"}}', 'v1:SEALED', 'ready', 'u', 1, 1)`,
			id, org, owner, name)
	}
	ins("c_org", "o1", "", "linear")
	ins("c_x", "o1", "x", "github")
	ins("c_y", "o1", "y", "github")
	ins("c_other", "o2", "", "linear")
	exec(`INSERT INTO connector_oauth_clients (id, org_id, name, auth_url, token_url, base_url, client_id, client_secret, created_by, created_at, updated_at)
		VALUES ('ocl1', 'o1', 'github', 'https://a', 'https://t', 'https://api.github.com', 'cid', 'v1:SEALED', 'u', 1, 1)`)
	start, err := head(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}

	x := Scope{Kind: KindOrg, UserID: "x", OrgID: "o1", Role: "member"}
	admin := Scope{Kind: KindOrg, UserID: "a", OrgID: "o1", Role: "admin"}
	keys := func(shape string, s Scope) string {
		t.Helper()
		rows, err := f.shapes[shape].Load(ctx, conn, s, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rows)
		if strings.Contains(string(b), "SEALED") {
			t.Fatalf("%s row carries a secret: %s", shape, b)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Key)
		}
		return strings.Join(out, ",")
	}
	if got := keys("connections", x); got != "c_org,c_x" {
		t.Fatalf("member sees %s", got)
	}
	if got := keys("connections", admin); got != "c_org,c_x,c_y" {
		t.Fatalf("admin sees %s", got)
	}
	if got := keys("oauth_clients", x); got != "ocl1" {
		t.Fatalf("oauth clients: %s", got)
	}
	rows, _ := f.shapes["connections"].Load(ctx, conn, x, []string{"c_x"})
	if r := rows[0].Value.(connectionRow); r.Ref != "owner:github" || r.Auth == nil || r.Auth.Type != "bearer" {
		t.Fatalf("row: %+v", r)
	}

	// Y's connection changes: X's stream hears nothing, the admin's does.
	exec(`UPDATE connections SET status = 'error', last_error = 'boom', updated_at = 2 WHERE id = 'c_y'`)
	exec(`UPDATE connections SET last_used_at = 5 WHERE id = 'c_org'`) // not logged
	exec(`DELETE FROM connections WHERE id = 'c_y'`)
	exec(`DELETE FROM connections WHERE id = 'c_org'`)
	tail := func(s Scope) string {
		t.Helper()
		_, evs, err := f.catchUp(ctx, f.shapes["connections"], s, start, map[string]bool{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range evs {
			out = append(out, e.Op+":"+e.Key)
		}
		return strings.Join(out, ",")
	}
	if got := tail(x); got != "delete:c_org" {
		t.Fatalf("member tail: %s", got)
	}
	if got := tail(admin); got != "delete:c_y,delete:c_org" {
		t.Fatalf("admin tail: %s", got)
	}
}
