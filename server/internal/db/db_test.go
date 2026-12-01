package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Both drivers must run the same migrations and triggers.
func TestMigrateBothDrivers(t *testing.T) {
	for _, driver := range []string{DriverTurso, DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			url := "file:" + filepath.Join(dir, "hoard.db")
			db, err := Open(ctx, driver, url, dir)
			if err != nil {
				t.Fatal(err)
			}
			// Second run is a no-op.
			if err := Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO orgs (id, slug, name, created_by, created_at, updated_at) VALUES ('o1','acme','Acme','u1',1,1)`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO api_keys (id, org_id, user_id, name, prefix, key_hash, created_at) VALUES ('k1','o1','u1','ci','hrd_ab','secret-hash',2)`); err != nil {
				t.Fatal(err)
			}
			// last_used_at churn must not hit the log; revocation must.
			if _, err := db.Exec(`UPDATE api_keys SET last_used_at = 3 WHERE id = 'k1'`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE api_keys SET revoked_at = 4 WHERE id = 'k1'`); err != nil {
				t.Fatal(err)
			}
			rows, err := db.Query(`SELECT tbl, op, row_json FROM changes ORDER BY seq`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var got []string
			for rows.Next() {
				var tbl, op, js string
				if err := rows.Scan(&tbl, &op, &js); err != nil {
					t.Fatal(err)
				}
				got = append(got, tbl+":"+op)
				if tbl == "api_keys" && (strings.Contains(js, "secret-hash") || strings.Contains(js, "key_hash")) {
					t.Fatalf("key hash leaked into change log: %s", js)
				}
			}
			want := []string{"orgs:insert", "api_keys:insert", "api_keys:update"}
			if len(got) != len(want) {
				t.Fatalf("changes = %v, want %v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("changes = %v, want %v", got, want)
				}
			}
		})
	}
}
