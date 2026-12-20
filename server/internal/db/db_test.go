package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	url := "file:" + filepath.Join(t.TempDir(), "hoard.db")
	conn, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO orgs (id, slug, name, created_by, created_at, updated_at) VALUES ('o1','acme','Acme','u1',1,1)`); err != nil {
		t.Fatal(err)
	}
}
