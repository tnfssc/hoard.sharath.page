package fnlogs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Resolver re-reads the caller of a long-lived request (api.Server.Resolve).
type Resolver func(r *http.Request) (*auth.Principal, error)

// Routes exposes logs on the core API. Any member of the app's org may read
// and clear them; see docs/core-api.md#function-logs.
//
//	GET    /apps/{id}/logs[?since=&after=&before=&limit=&level=&kind=&requestId=]
//	GET    /apps/{id}/logs?follow=1[&...]   live tail (SSE)
//	DELETE /apps/{id}/logs
func (s *Service) Routes(resolve Resolver) []api.Route {
	return []api.Route{
		{Pattern: "GET /apps/{id}/logs", Handler: func(w http.ResponseWriter, r *http.Request) error {
			return s.serveGet(w, r, resolve)
		}},
		{Pattern: "DELETE /apps/{id}/logs", Handler: s.serveClear},
	}
}

// Retention describes the ring for clients (empty states, help text).
type Retention struct {
	MaxEntries         int `json:"maxEntries"`
	MaxAgeHours        int `json:"maxAgeHours"`
	MaxMessageBytes    int `json:"maxMessageBytes"`
	MaxLinesPerRequest int `json:"maxLinesPerRequest"`
}

func (s *Service) retention() Retention {
	return Retention{MaxEntries: s.KeepPerApp, MaxAgeHours: int(s.MaxAge / time.Hour),
		MaxMessageBytes: MaxMessageBytes, MaxLinesPerRequest: MaxLinesPerRequest}
}

// appInOrg returns whether the app's logs are on; store.ErrNotFound when
// the app isn't in orgID, so other tenants' ids are indistinguishable from
// unknown ones.
func (s *Service) appInOrg(ctx context.Context, orgID, appID string) (bool, error) {
	var on bool
	err := s.st.DB().QueryRowContext(ctx, `SELECT logs_enabled FROM apps WHERE id = ? AND org_id = ?`, appID, orgID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, store.ErrNotFound
	}
	return on, err
}

// parseSince accepts unix milliseconds, RFC 3339, or a duration back from
// now ("90s", "10m", "2h", "3d").
func parseSince(v string, now time.Time) (int64, error) {
	if v == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
		return n, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UnixMilli(), nil
	}
	if d, ok := strings.CutSuffix(v, "d"); ok {
		if n, err := strconv.Atoi(d); err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour).UnixMilli(), nil
		}
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(-d).UnixMilli(), nil
	}
	return 0, fmt.Errorf("bad since")
}

func parseFilter(r *http.Request, now time.Time, follow bool) (Filter, int, error) {
	q := r.URL.Query()
	var f Filter
	var err error
	bad := func(msg string) (Filter, int, error) {
		return Filter{}, 0, api.Error(http.StatusBadRequest, "invalid", msg)
	}
	if f.Since, err = parseSince(q.Get("since"), now); err != nil {
		return bad("since must be unix milliseconds, an RFC 3339 time, or a duration like 10m, 2h or 3d.")
	}
	for name, dst := range map[string]*int64{"after": &f.After, "before": &f.Before} {
		if v := q.Get(name); v != "" {
			if *dst, err = strconv.ParseInt(v, 10, 64); err != nil || *dst < 0 {
				return bad(name + " must be an entry id.")
			}
		}
	}
	// EventSource reconnects send the last id they saw.
	if id, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64); err == nil && id > f.After {
		f.After = id
	}
	if follow && f.Before > 0 {
		return bad("before can't be combined with follow.")
	}
	if f.MinLevel = q.Get("level"); f.MinLevel != "" && !ValidLevel(f.MinLevel) {
		return bad("level must be debug, info, warn or error.")
	}
	if f.Kind = q.Get("kind"); f.Kind != "" && f.Kind != KindLog && f.Kind != KindRequest {
		return bad("kind must be log or request.")
	}
	f.RequestID = q.Get("requestId")
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		min := 1
		if follow {
			min = 0 // follow with no backlog
		}
		if err != nil || n < min || n > 1000 {
			return bad(fmt.Sprintf("limit must be %d..1000.", min))
		}
		limit = n
	}
	return f, limit, nil
}

func (s *Service) serveGet(w http.ResponseWriter, r *http.Request, resolve Resolver) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	appID := r.PathValue("id")
	on, err := s.appInOrg(r.Context(), orgID, appID)
	if err != nil {
		return err
	}
	follow := r.URL.Query().Get("follow")
	isFollow := follow != "" && follow != "0" && follow != "false"
	f, limit, err := parseFilter(r, s.now(), isFollow)
	if err != nil {
		return err
	}
	if isFollow {
		return s.follow(w, r, orgID, appID, on, f, limit, resolve)
	}
	entries, more, err := s.Query(r.Context(), appID, f, limit)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"entries": entries, "hasMore": more, "logsEnabled": on,
		"retention": s.retention()})
	return nil
}

func (s *Service) serveClear(w http.ResponseWriter, r *http.Request) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	appID := r.PathValue("id")
	if _, err := s.appInOrg(r.Context(), orgID, appID); err != nil {
		return err
	}
	n, err := s.Clear(r.Context(), appID)
	if err != nil {
		return err
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"deleted": n})
	return nil
}

// follow streams the backlog, then live entries, as SSE:
//
//	event: ready    {"logsEnabled":bool,"retention":{...}}  once, after the backlog
//	event: entry    Entry, with id: <entry id>
//	event: dropped  {"count":n}  the tail fell behind and lost n entries
//	event: end      {"reason":"scope"|"not_found"}  then the stream closes
//	: ping          every Heartbeat
//
// Entries are recorded and sent before they are flushed, so a line shows in
// the tail as soon as the event worker reports it.
func (s *Service) follow(w http.ResponseWriter, r *http.Request, orgID, appID string, on bool, f Filter, limit int, resolve Resolver) error {
	ctx := r.Context()
	sb := s.subscribe(appID)
	defer s.unsubscribe(appID, sb)

	// Subscribed first, then read: anything recorded in between is in both
	// and skipped below by id.
	var backlog []Entry
	if limit > 0 || f.After > 0 {
		n := limit
		if f.After > 0 {
			n = 1000
		}
		var err error
		if backlog, _, err = s.Query(ctx, appID, f, n); err != nil {
			return err
		}
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	write := func(event string, id int64, v any) error {
		b, _ := json.Marshal(v)
		var sb strings.Builder
		if id > 0 {
			fmt.Fprintf(&sb, "id: %d\n", id)
		}
		fmt.Fprintf(&sb, "event: %s\ndata: %s\n\n", event, b)
		if _, err := w.Write([]byte(sb.String())); err != nil {
			return err
		}
		return rc.Flush()
	}
	if _, err := w.Write([]byte("retry: 3000\n\n")); err != nil {
		return nil
	}
	last := f.After
	for _, e := range backlog {
		if write("entry", e.ID, e) != nil {
			return nil
		}
		last = max(last, e.ID)
	}
	if write("ready", 0, map[string]any{"logsEnabled": on, "retention": s.retention()}) != nil {
		return nil
	}

	beat := time.NewTicker(s.Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-sb.ch:
			if e.ID <= last || !f.match(e) {
				continue
			}
			last = e.ID
			if write("entry", e.ID, e) != nil {
				return nil
			}
			if n := sb.takeDropped(); n > 0 {
				if write("dropped", 0, map[string]int64{"count": n}) != nil {
					return nil
				}
			}
		case <-beat.C:
			if n := sb.takeDropped(); n > 0 {
				if write("dropped", 0, map[string]int64{"count": n}) != nil {
					return nil
				}
			}
			if reason := s.recheck(r, orgID, appID, resolve); reason != "" {
				_ = write("end", 0, map[string]string{"reason": reason})
				return nil
			}
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return nil
			}
			if rc.Flush() != nil {
				return nil
			}
		}
	}
}

// recheck ends a tail whose caller signed out, lost the org or switched to
// another one, or whose app was deleted.
func (s *Service) recheck(r *http.Request, orgID, appID string, resolve Resolver) string {
	if resolve != nil {
		p, err := resolve(r)
		if err != nil || p == nil {
			return "scope"
		}
		if o, err := auth.RequireActiveOrg(p); err != nil || o != orgID {
			return "scope"
		}
	}
	if _, err := s.appInOrg(r.Context(), orgID, appID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "not_found"
		}
	}
	return ""
}
