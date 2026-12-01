package metering

import (
	"context"
	"path/filepath"
	"testing"

	"hoard.sharath.page/server/internal/db"
	"hoard.sharath.page/server/internal/store"
)

func TestMeterPersistsAndEnforces(t *testing.T) {
	for _, driver := range []string{db.DriverTurso, db.DriverSQLite} {
		t.Run(driver, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			conn, err := db.Open(ctx, driver, "file:"+filepath.Join(dir, "t.db"), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			st := store.New(conn)
			st.Write(ctx, func(tx store.Tx) error {
				return store.CreateOrg(ctx, tx, &store.Org{ID: "o", Slug: "acme", Name: "A"}, "u", "m", 1)
			})
			m := New(st)
			for i := 0; i < 2; i++ {
				if ok, err := m.AllowRequest(ctx, "o", "a1", 3); !ok || err != nil {
					t.Fatalf("refused: %v", err)
				}
			}
			m.Add("o", "a1", Counters{WallMs: 5, CPUMs: 2, EgressBytes: 100, Subrequests: 1})
			m.Add("o", "a2", Counters{StaticRequests: 1})
			if err := m.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			m.Add("o", "a1", Counters{CPUMs: 3})
			if err := m.Flush(ctx); err != nil {
				t.Fatal(err)
			}

			// A restarted process sees the persisted count.
			m2 := New(st)
			if ok, _ := m2.AllowRequest(ctx, "o", "a1", 3); !ok {
				t.Fatal("third request refused")
			}
			if ok, _ := m2.AllowRequest(ctx, "o", "a1", 3); ok {
				t.Fatal("fourth request allowed")
			}
			m2.Flush(ctx)

			rows, err := Daily(ctx, st.DB(), "o", "a1", "2000-01-01")
			if err != nil || len(rows) != 1 {
				t.Fatalf("rows %v %v", rows, err)
			}
			want := Counters{Requests: 3, WallMs: 5, CPUMs: 5, EgressBytes: 100, Subrequests: 1}
			if rows[0].Counters != want {
				t.Fatalf("got %+v want %+v", rows[0].Counters, want)
			}
			u, _ := store.GetUsage(ctx, st.DB(), "o")
			if u.FnRequestsDay != 3 {
				t.Fatalf("org usage requests today = %d", u.FnRequestsDay)
			}
		})
	}
}
