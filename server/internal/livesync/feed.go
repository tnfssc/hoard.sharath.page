package livesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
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
}

func New(st *store.Store, shapes ...Shape) *Feed {
	f := &Feed{st: st, shapes: map[string]Shape{}, Heartbeat: DefaultHeartbeat, Retention: DefaultRetention}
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

// Serve handles one sync request for principal p. Errors returned before a
// stream starts (unknown shape, auth, bad offset) are for the caller to map
// to an HTTP response; once streaming, problems end the stream instead.
func (f *Feed) Serve(w http.ResponseWriter, r *http.Request, p *auth.Principal, recheck Recheck) error {
	sh, ok := f.shapes[r.PathValue("shape")]
	if !ok {
		return ErrUnknownShape
	}
	scope, err := authorize(sh.Kind, p)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	if q.Get("live") == "" {
		return f.snapshot(w, r, sh, scope)
	}
	offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		return ErrBadOffset
	}
	// EventSource reconnects resend the last up-to-date id.
	if id, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && id > offset {
		offset = id
	}
	return f.stream(w, r, sh, scope, offset, q.Get("scope"), recheck)
}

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

type changeEvent struct {
	Op    string `json:"op"` // upsert | delete
	Key   string `json:"key"`
	Value any    `json:"value,omitempty"`
}

var errCompacted = errors.New("offset below retained change log")

func (f *Feed) stream(w http.ResponseWriter, r *http.Request, sh Shape, s Scope, offset int64, wantScope string, recheck Recheck) error {
	ctx := r.Context()
	db := f.st.DB()
	h, err := head(ctx, db)
	if err != nil {
		return err
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	out := &sse{w: w, rc: rc}
	out.raw("retry: 3000\n\n")
	defer out.flush()

	token := scopeToken(s)
	if (wantScope != "" && wantScope != token) || offset > h {
		out.event("must-refetch", "", map[string]string{"reason": "scope"})
		return nil
	}

	sent := map[string]bool{}
	beat := time.NewTicker(f.Heartbeat)
	defer beat.Stop()
	for {
		// Take the wake-up channel before reading: a commit after this point
		// closes it, so no change can slip between a read and the wait.
		wake := f.st.Changed()
		next, events, err := f.catchUp(ctx, sh, s, offset, sent)
		if errors.Is(err, errCompacted) {
			out.event("must-refetch", "", map[string]string{"reason": "offset"})
			return nil
		}
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "sync stream", "shape", sh.Name, "err", err)
			}
			return nil
		}
		for _, ev := range events {
			out.event("change", "", ev)
		}
		offset = next
		out.event("up-to-date", strconv.FormatInt(offset, 10), map[string]int64{"offset": offset})
		out.flush()
		if out.err != nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-beat.C:
		}
		p, err := recheck(ctx)
		if err != nil && ctx.Err() == nil && !isAuthErr(err) {
			slog.ErrorContext(ctx, "sync recheck", "shape", sh.Name, "err", err)
			return nil
		}
		if now, err := authorize(sh.Kind, p); err != nil || scopeToken(now) != token {
			out.event("must-refetch", "", map[string]string{"reason": "scope"})
			return nil
		}
	}
}

func isAuthErr(err error) bool {
	return errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, store.ErrNotFound)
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
