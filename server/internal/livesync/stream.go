package livesync

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// maxShapesPerStream bounds one multiplexed stream.
const maxShapesPerStream = 32

// ErrBadSubscription: a multiplexed stream needs live=1 and s=shape:offset[:scope].
var ErrBadSubscription = errors.New("live=1 and one s=shape:offset[:scope] per shape are required")

// changeEvent is one row change; shape says which subscription it is for.
type changeEvent struct {
	Shape string `json:"shape"`
	Op    string `json:"op"` // upsert | delete
	Key   string `json:"key"`
	Value any    `json:"value,omitempty"`
}

var errCompacted = errors.New("offset below retained change log")

// sub is one shape followed by a stream.
type sub struct {
	shape  Shape
	scope  Scope
	token  string // scope token now
	want   string // scope token of the client's snapshot ("" = don't check)
	denied bool   // the caller may not read the shape (any more)
	offset int64
	sent   map[string]bool
}

// Serve handles GET .../sync/{shape} for principal p: a snapshot, or with
// ?offset=N&live=1 a stream of that one shape. Errors returned before a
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
	s := &sub{shape: sh, scope: scope, token: scopeToken(scope), want: q.Get("scope"), offset: offset}
	return f.stream(w, r, []*sub{s}, recheck)
}

// ServeMux handles GET .../sync?live=1&s=members:12:tok&s=my_orgs:12:tok —
// one stream for every shape a page follows. Browsers allow about six
// HTTP/1.1 connections per host; a stream per collection would starve
// ordinary requests. A shape the caller may not read gets must-refetch
// (its snapshot request then reports the real error).
func (f *Feed) ServeMux(w http.ResponseWriter, r *http.Request, p *auth.Principal, recheck Recheck) error {
	if err := auth.RequireUser(p); err != nil {
		return err
	}
	q := r.URL.Query()
	specs := q["s"]
	if q.Get("live") == "" || len(specs) == 0 || len(specs) > maxShapesPerStream {
		return ErrBadSubscription
	}
	subs := make([]*sub, 0, len(specs))
	seen := map[string]bool{}
	for _, spec := range specs {
		name, rest, _ := strings.Cut(spec, ":")
		off, want, _ := strings.Cut(rest, ":")
		sh, ok := f.shapes[name]
		if !ok {
			return ErrUnknownShape
		}
		offset, err := strconv.ParseInt(off, 10, 64)
		if err != nil || offset < 0 || seen[name] {
			return ErrBadSubscription
		}
		seen[name] = true
		s := &sub{shape: sh, want: want, offset: offset}
		if s.scope, err = authorize(sh.Kind, p); err != nil {
			s.denied = true
		}
		s.token = scopeToken(s.scope)
		subs = append(subs, s)
	}
	return f.stream(w, r, subs, recheck)
}

func (f *Feed) stream(w http.ResponseWriter, r *http.Request, subs []*sub, recheck Recheck) error {
	ctx := r.Context()
	h, err := head(ctx, f.st.DB())
	if err != nil {
		return err
	}

	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	// no-transform: proxies (Cloudflare) must not compress or buffer the stream.
	hdr.Set("Cache-Control", "no-store, no-transform")
	hdr.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	out := &sse{w: w, rc: rc}
	out.raw("retry: 3000\n\n")
	defer out.flush()

	refetch := func(s *sub, reason string) {
		out.event("must-refetch", "", map[string]string{"shape": s.shape.Name, "reason": reason})
	}
	// EventSource reconnects resend the last up-to-date id, which every
	// subscription of this stream had reached.
	lastID, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	live := subs[:0]
	for _, s := range subs {
		s.offset = max(s.offset, lastID)
		switch {
		case s.denied, s.want != "" && s.want != s.token:
			refetch(s, "scope")
		case s.offset > h: // a log from another database (reset, restore)
			refetch(s, "offset")
		default:
			s.sent = map[string]bool{}
			live = append(live, s)
		}
	}

	beat := time.NewTicker(f.Heartbeat)
	defer beat.Stop()
	for len(live) > 0 {
		// Take the wake-up channel before reading: a commit after this point
		// closes it, so no change can slip between a read and the wait.
		wake := f.st.Changed()
		kept := live[:0]
		upTo := int64(-1)
		for _, s := range live {
			next, events, err := f.catchUp(ctx, s.shape, s.scope, s.offset, s.sent)
			if errors.Is(err, errCompacted) {
				refetch(s, "offset")
				continue
			}
			if err != nil {
				if ctx.Err() == nil {
					slog.ErrorContext(ctx, "sync stream", "shape", s.shape.Name, "err", err)
				}
				return nil
			}
			for _, ev := range events {
				ev.Shape = s.shape.Name
				out.event("change", "", ev)
			}
			s.offset = next
			if upTo < 0 || next < upTo {
				upTo = next
			}
			kept = append(kept, s)
		}
		live = kept
		if len(live) == 0 {
			return nil
		}
		// Every subscription has applied up to upTo; it also confirms txids
		// whose rows this caller can't see.
		out.event("up-to-date", strconv.FormatInt(upTo, 10), map[string]int64{"offset": upTo})
		out.flush()
		if out.err != nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return nil
		case <-f.closing:
			return nil
		case <-wake:
		case <-beat.C:
		}
		p, err := recheck(ctx)
		if err != nil && ctx.Err() == nil && !isAuthErr(err) {
			slog.ErrorContext(ctx, "sync recheck", "err", err)
			return nil
		}
		kept = live[:0]
		for _, s := range live {
			if now, err := authorize(s.shape.Kind, p); err != nil || scopeToken(now) != s.token {
				refetch(s, "scope")
			} else {
				kept = append(kept, s)
			}
		}
		live = kept
	}
	return nil
}

func isAuthErr(err error) bool {
	return errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, store.ErrNotFound)
}
