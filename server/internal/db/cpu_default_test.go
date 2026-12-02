package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// Migration 0009 moves org_quotas rows at the old 10 ms default to 50 ms and
// leaves NULL (follows the default) and other overrides alone.
func TestCPUDefaultMigrationBothDrivers(t *testing.T) {
	for _, driver := range []string{DriverTurso, DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			db, err := Open(ctx, driver, "file:"+filepath.Join(dir, "hoard.db"), dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = '0009_cpu_default_50ms'`); err != nil {
				t.Fatal(err)
			}
			for _, row := range []struct {
				org string
				cpu any
			}{{"old", 10}, {"null", nil}, {"custom", 20}} {
				if _, err := db.Exec(`INSERT INTO org_quotas (org_id, cpu_ms_per_request, updated_at) VALUES (?, ?, 1)`, row.org, row.cpu); err != nil {
					t.Fatal(err)
				}
			}
			if err := Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			want := map[string]sql.NullInt64{
				"old":    {Int64: 50, Valid: true},
				"null":   {},
				"custom": {Int64: 20, Valid: true},
			}
			for org, w := range want {
				var got sql.NullInt64
				if err := db.QueryRow(`SELECT cpu_ms_per_request FROM org_quotas WHERE org_id = ?`, org).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != w {
					t.Fatalf("%s: cpu_ms_per_request = %+v, want %+v", org, got, w)
				}
			}
		})
	}
}
