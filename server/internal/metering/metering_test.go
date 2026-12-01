package metering

import (
	"context"
	"path/filepath"
	"testing"
	"time"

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

// Flushes write counters every time, but the live feed hears about a row at
// most once per PublishEvery: right away, then once more when the gap ends.
func TestMeterThrottlesPublishing(t *testing.T) {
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
			m := New(st)
			clock := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
			m.now = func() time.Time { return clock }
			logged := func() (n int) {
				t.Helper()
				if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM changes WHERE tbl = 'usage_daily'`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			step := func(d time.Duration, c Counters) {
				t.Helper()
				clock = clock.Add(d)
				m.Add("o", "a1", c)
				if err := m.Flush(ctx); err != nil {
					t.Fatal(err)
				}
			}

			step(0, Counters{Requests: 1})
			if n := logged(); n != 1 {
				t.Fatalf("leading edge: %d log rows", n)
			}
			step(5*time.Second, Counters{Requests: 1})
			step(5*time.Second, Counters{Requests: 1})
			if n := logged(); n != 1 {
				t.Fatalf("inside the gap: %d log rows", n)
			}
			var requests int64
			conn.QueryRowContext(ctx, `SELECT requests FROM usage_daily WHERE app_id = 'a1'`).Scan(&requests)
			if requests != 3 {
				t.Fatalf("counters must still land every flush: %d", requests)
			}
			// Trailing edge: an idle flush after the gap publishes the rest.
			clock = clock.Add(time.Minute)
			if err := m.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			if n := logged(); n != 2 {
				t.Fatalf("trailing edge: %d log rows", n)
			}
			var org, rowID string
			conn.QueryRowContext(ctx, `SELECT org_id, row_id FROM changes WHERE tbl = 'usage_daily' ORDER BY seq DESC LIMIT 1`).Scan(&org, &rowID)
			if org != "o" || rowID != "a1/2026-12-02" {
				t.Fatalf("log row %s %s", org, rowID)
			}
			// Nothing new: nothing logged.
			clock = clock.Add(time.Hour)
			m.Flush(ctx)
			if n := logged(); n != 2 {
				t.Fatalf("idle: %d log rows", n)
			}
		})
	}
}
