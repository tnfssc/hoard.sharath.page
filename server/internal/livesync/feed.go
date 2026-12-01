package livesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// DefaultHeartbeat keeps idle streams well inside proxy idle timeouts
// (Cloudflare Tunnel: 100 s response timeout, 125 s idle) and bounds how
// long an expired session or banned user can keep a stream open.
const DefaultHeartbeat = 15 * time.Second

// Feed serves shapes over HTTP: GET .../sync/{shape} for a snapshot and
// GET .../sync/{shape}?offset=N&live=1 for the SSE tail.
type Feed struct {
	st        *store.Store
	shapes    map[string]Shape
	Heartbeat time.Duration
	Retention Retention

	closing   chan struct{}
	closeOnce sync.Once
}

func New(st *store.Store, shapes ...Shape) *Feed {
	f := &Feed{st: st, shapes: map[string]Shape{}, Heartbeat: DefaultHeartbeat, Retention: DefaultRetention,
		closing: make(chan struct{})}
	for _, sh := range shapes {
		f.Register(sh)
	}
	return f
}

// Register adds a shape. Names are unique; a duplicate is a programming error.
func (f *Feed) Register(sh Shape) {
	if _, dup := f.shapes[sh.Name]; dup {
		panic("livesync: duplicate shape " + sh.Name)
	}
	if sh.Load == nil || len(sh.Tables) == 0 {
		panic("livesync: shape " + sh.Name + " needs Load and Tables")
	}
	f.shapes[sh.Name] = sh
}

// Close ends open live streams; clients reconnect and resume from their last
// event id. Streams never finish on their own, so call it when the HTTP server
// starts shutting down, or Shutdown waits out its whole timeout.
func (f *Feed) Close() { f.closeOnce.Do(func() { close(f.closing) }) }

// Run compacts the change log hourly until ctx ends.
func (f *Feed) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if _, err := Compact(ctx, f.st, f.Retention, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("sync compaction", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Recheck re-resolves the caller from the request's credentials, without
// side effects. Streams call it after every wake-up.
type Recheck func(ctx context.Context) (*auth.Principal, error)

func scopeToken(s Scope) string {
	sum := sha256.Sum256([]byte(s.fingerprint()))
	return hex.EncodeToString(sum[:8])
}

// snapshot reads the log head first, then the rows. Anything committed in
// between is both in the rows and replayed by the stream from that offset;
// replays are idempotent upserts, so nothing is lost and nothing breaks.
func (f *Feed) snapshot(w http.ResponseWriter, r *http.Request, sh Shape, s Scope) error {
	ctx := r.Context()
	db := f.st.DB()
	offset, err := head(ctx, db)
	if err != nil {
		return err
	}
	rows, err := sh.Load(ctx, db, s, nil)
	if err != nil {
		return err
	}
	values := make([]any, len(rows))
	for i, row := range rows {
		values[i] = row.Value
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	return json.NewEncoder(w).Encode(map[string]any{"offset": offset, "scope": scopeToken(s), "rows": values})
}

// catchUp turns the changes in (from, head] into shape events. It reads the
// compaction mark after the changes: if retention removed anything past from
// before the read, the mark shows it.
func (f *Feed) catchUp(ctx context.Context, sh Shape, s Scope, from int64, sent map[string]bool) (int64, []changeEvent, error) {
	db := f.st.DB()
	to, err := head(ctx, db)
	if err != nil || to <= from {
		return max(to, from), nil, err
	}
	changes, err := changesAfter(ctx, db, sh, s, from, to)
	if err != nil {
		return 0, nil, err
	}
	through, err := compactedThrough(ctx, db)
	if err != nil {
		return 0, nil, err
	}
	if from < through {
		return 0, nil, errCompacted
	}

	var keys []string
	rel := map[string]Relevance{}
	for _, c := range changes {
		key, r := sh.route(c, s)
		if r == Skip || key == "" {
			continue
		}
		if _, seen := rel[key]; !seen {
			keys = append(keys, key)
		}
		rel[key] = max(rel[key], r)
	}
	if len(keys) == 0 {
		return to, nil, nil
	}
	rows, err := sh.Load(ctx, db, s, keys)
	if err != nil {
		return 0, nil, err
	}
	visible := make(map[string]any, len(rows))
	for _, row := range rows {
		visible[row.Key] = row.Value
	}
	var events []changeEvent
	for _, key := range keys {
		if v, ok := visible[key]; ok {
			events = append(events, changeEvent{Op: "upsert", Key: key, Value: v})
			sent[key] = true
		} else if rel[key] == Own || sent[key] {
			events = append(events, changeEvent{Op: "delete", Key: key})
			delete(sent, key)
		}
	}
	return to, events, nil
}

// sse writes Server-Sent Events and remembers the first write error.
type sse struct {
	w   io.Writer
	rc  *http.ResponseController
	err error
}

func (s *sse) raw(text string) {
	if s.err == nil {
		_, s.err = io.WriteString(s.w, text)
	}
}

func (s *sse) flush() {
	if s.err == nil {
		s.err = s.rc.Flush()
	}
}

func (s *sse) event(name, id string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		s.err = err
		return
	}
	msg := "event: " + name + "\n"
	if id != "" {
		msg += "id: " + id + "\n"
	}
	s.raw(fmt.Sprintf("%sdata: %s\n\n", msg, b))
}
