package livesync

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

// OrgSQL is the one-line extension point for data-plane tables; it must run
// on both drivers, honour the org filter and the key filter.
func TestOrgSQL(t *testing.T) {
	for _, d := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(d, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			conn, err := db.Open(ctx, d, "file:"+filepath.Join(dir, "t.db"), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			st := store.New(conn)
			if _, err := st.Write(ctx, func(tx store.Tx) error {
				for i, org := range []string{"o1", "o1", "o2"} {
					k := &store.APIKey{ID: fmt.Sprint("k", i), OrgID: org, UserID: "u", Name: fmt.Sprint("n", i), Prefix: "p"}
					if err := store.CreateAPIKey(ctx, tx, k, fmt.Sprint("h", i)); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			sh := OrgSQL("keys", "api_keys", "id", `SELECT id, json_object('id', id, 'name', name) FROM api_keys WHERE org_id = ? AND %s ORDER BY id`)
			f := New(st, sh)
			load := f.shapes["keys"].Load
			s := Scope{Kind: KindOrg, OrgID: "o1"}

			all, err := load(ctx, conn, s, nil)
			if err != nil || len(all) != 2 {
				t.Fatalf("all: %v %v", all, err)
			}
			var v struct{ ID, Name string }
			if err := json.Unmarshal(all[1].Value.(json.RawMessage), &v); err != nil || v.ID != "k1" || v.Name != "n1" {
				t.Fatalf("row json: %v %v", v, err)
			}
			some, err := load(ctx, conn, s, []string{"k1", "k2", "missing"})
			if err != nil || len(some) != 1 || some[0].Key != "k1" {
				t.Fatalf("keyed load must stay in org: %v %v", some, err)
			}
		})
	}
}
