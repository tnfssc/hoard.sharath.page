// Package metering counts data-plane usage per org, app and UTC day,
// enforces the daily function request quota, and flushes the counters to
// usage_daily. Counting is in memory (one hoard process owns the data dir) and
// flushed every few seconds, so a crash loses at most that window.
package metering

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/store"
)

// Counters are additive usage amounts.
type Counters struct {
	Requests       int64 `json:"requests"`
	StaticRequests int64 `json:"staticRequests"`
	WallMs         int64 `json:"wallMs"`
	CPUMs          int64 `json:"cpuMs"`
	EgressBytes    int64 `json:"egressBytes"`
	Subrequests    int64 `json:"subrequests"`
}

func (c *Counters) add(o Counters) {
	c.Requests += o.Requests
	c.StaticRequests += o.StaticRequests
	c.WallMs += o.WallMs
	c.CPUMs += o.CPUMs
	c.EgressBytes += o.EgressBytes
	c.Subrequests += o.Subrequests
}

func (c Counters) zero() bool { return c == Counters{} }

type key struct{ org, app, day string }

type orgDay struct{ org, day string }

// DefaultPublishEvery caps how often one usage_daily row is announced on the
// live sync feed (see Meter.PublishEvery).
const DefaultPublishEvery = time.Minute

// Meter accumulates usage and answers "how many function requests has this
// org made today" without a query per request.
type Meter struct {
	st  *store.Store
	now func() time.Time
	// PublishEvery is the minimum gap between two change-log entries for one
	// usage_daily row. Counters still land every flush; only the live feed's
	// view is throttled (leading edge, then at most once per gap), so steady
	// traffic costs one log row per app per minute instead of one per flush.
	PublishEvery time.Duration

	mu      sync.Mutex
	pending map[key]*Counters
	// today holds per-org request totals for a day: the persisted sum read on
	// first use plus everything counted since.
	today map[orgDay]int64
	// dirty rows changed since they were last published; published holds
	// when (unix ms) each row was last published.
	dirty     map[key]bool
	published map[key]int64
}

func New(st *store.Store) *Meter {
	return &Meter{st: st, now: time.Now, PublishEvery: DefaultPublishEvery, pending: map[key]*Counters{},
		today: map[orgDay]int64{}, dirty: map[key]bool{}, published: map[key]int64{}}
}

// Day formats t as the usage_daily day key.
func Day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// Add records usage for an app.
func (m *Meter) Add(orgID, appID string, c Counters) {
	if orgID == "" || c.zero() {
		return
	}
	day := Day(m.now())
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key{orgID, appID, day}
	p, ok := m.pending[k]
	if !ok {
		p = &Counters{}
		m.pending[k] = p
	}
	p.add(c)
	od := orgDay{orgID, day}
	if _, seeded := m.today[od]; seeded {
		m.today[od] += c.Requests
	}
}

// AllowRequest reserves one function request against the org's daily limit.
// It returns false once the limit is reached. The reservation is the request
// count itself: callers then Add the rest of the request's usage with
// Requests left at zero.
func (m *Meter) AllowRequest(ctx context.Context, orgID, appID string, limit int64) (bool, error) {
	day := Day(m.now())
	od := orgDay{orgID, day}
	m.mu.Lock()
	n, seeded := m.today[od]
	m.mu.Unlock()
	if !seeded {
		var persisted int64
		if err := m.st.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(requests), 0) FROM usage_daily WHERE org_id = ? AND day = ?`,
			orgID, day).Scan(&persisted); err != nil {
			return false, err
		}
		m.mu.Lock()
		if _, again := m.today[od]; !again {
			// Count pending (unflushed) requests for this org-day too.
			for k, c := range m.pending {
				if k.org == orgID && k.day == day {
					persisted += c.Requests
				}
			}
			m.today[od] = persisted
		}
		n = m.today[od]
		m.mu.Unlock()
	}
	if n >= limit {
		return false, nil
	}
	m.Add(orgID, appID, Counters{Requests: 1})
	return true, nil
}

// Run flushes every interval until ctx ends, then flushes once more.
func (m *Meter) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := m.Flush(context.Background()); err != nil {
				slog.Warn("metering final flush", "err", err)
			}
			return
		case <-t.C:
			if err := m.Flush(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("metering flush", "err", err)
			}
		}
	}
}

// Flush writes pending counters to usage_daily and publishes rows that are
// due (see PublishEvery). On failure everything is merged back so nothing is
// lost.
func (m *Meter) Flush(ctx context.Context) error {
	m.mu.Lock()
	batch := m.pending
	m.pending = map[key]*Counters{}
	now := m.now()
	nowMs := now.UnixMilli()
	// Drop other days' quota totals so the map doesn't grow forever.
	today := Day(now)
	for od := range m.today {
		if od.day != today {
			delete(m.today, od)
		}
	}
	for k := range batch {
		m.dirty[k] = true
	}
	var publish []key
	for k := range m.dirty {
		if nowMs-m.published[k] >= m.PublishEvery.Milliseconds() {
			publish = append(publish, k)
			delete(m.dirty, k)
		}
	}
	m.mu.Unlock()
	if len(batch) == 0 && len(publish) == 0 {
		return nil
	}
	_, err := m.st.Write(ctx, func(tx store.Tx) error {
		orgs := map[string]bool{}
		for k, c := range batch {
			if _, err := tx.ExecContext(ctx, `INSERT INTO usage_daily
				(org_id, app_id, day, requests, static_requests, wall_ms, cpu_ms, egress_bytes, subrequests)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (org_id, app_id, day) DO UPDATE SET
				requests = requests + excluded.requests, static_requests = static_requests + excluded.static_requests,
				wall_ms = wall_ms + excluded.wall_ms, cpu_ms = cpu_ms + excluded.cpu_ms,
				egress_bytes = egress_bytes + excluded.egress_bytes, subrequests = subrequests + excluded.subrequests`,
				k.org, k.app, k.day, c.Requests, c.StaticRequests, c.WallMs, c.CPUMs, c.EgressBytes, c.Subrequests); err != nil {
				return err
			}
			if k.day == today {
				orgs[k.org] = true
			}
		}
		for org := range orgs {
			if _, err := tx.ExecContext(ctx, `UPDATE org_usage SET fn_requests_today =
				(SELECT COALESCE(SUM(requests), 0) FROM usage_daily WHERE org_id = ? AND day = ?), updated_at = ? WHERE org_id = ?`,
				org, today, nowMs, org); err != nil {
				return err
			}
		}
		// The usage_daily_pub trigger logs these for the live feed.
		for _, k := range publish {
			if _, err := tx.ExecContext(ctx, `UPDATE usage_daily SET published_at = ? WHERE org_id = ? AND app_id = ? AND day = ?`,
				nowMs, k.org, k.app, k.day); err != nil {
				return err
			}
		}
		return nil
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		for k, c := range batch {
			p, ok := m.pending[k]
			if !ok {
				m.pending[k] = c
				continue
			}
			p.add(*c)
		}
		for _, k := range publish {
			m.dirty[k] = true
		}
		return err
	}
	for _, k := range publish {
		m.published[k] = nowMs
	}
	// Past days stop changing once their dirty rows are out.
	for k := range m.published {
		if k.day != today && !m.dirty[k] {
			delete(m.published, k)
		}
	}
	return nil
}

// Row is one usage_daily row.
type Row struct {
	AppID string `json:"appId"`
	Day   string `json:"day"`
	Counters
}

// Daily returns an org's usage rows since a day (inclusive), optionally for
// one app, newest first.
func Daily(ctx context.Context, q store.Q, orgID, appID, since string) ([]Row, error) {
	query := `SELECT app_id, day, requests, static_requests, wall_ms, cpu_ms, egress_bytes, subrequests
		FROM usage_daily WHERE org_id = ? AND day >= ?`
	args := []any{orgID, since}
	if appID != "" {
		query += ` AND app_id = ?`
		args = append(args, appID)
	}
	query += ` ORDER BY day DESC, app_id`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.AppID, &r.Day, &r.Requests, &r.StaticRequests, &r.WallMs, &r.CPUMs, &r.EgressBytes, &r.Subrequests); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
