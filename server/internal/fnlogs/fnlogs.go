// Package fnlogs keeps function logs: console output from user workers and
// one record per invocation, per app, opt-in (apps.logs_enabled). Entries are
// buffered in memory, fanned out to live tails at once and flushed to the
// fn_logs table every second without waking the sync feed. Each app keeps a
// ring of its newest KeepPerApp entries, none older than MaxAge.
package fnlogs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"hoard.sharath.page/server/internal/store"
)

const (
	// MaxMessageBytes caps one entry's message; longer text is cut.
	MaxMessageBytes = 4096
	// MaxLinesPerRequest caps console lines kept per request (and per app
	// per minute for lines outside any request, e.g. module top level).
	MaxLinesPerRequest = 100
	// DefaultKeepPerApp and DefaultMaxAge bound the per-app ring.
	DefaultKeepPerApp = 10_000
	DefaultMaxAge     = 3 * 24 * time.Hour
	// maxPending bounds the unflushed buffer if the database stalls.
	maxPending = 20_000
	// slack lets the isolate's own "N lines dropped" notice and an
	// exception's stack through after MaxLinesPerRequest lines.
	slack = 5
)

// Kinds and levels.
const (
	KindLog     = "log"
	KindRequest = "request"

	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// Request outcomes.
const (
	OutcomeOK            = "ok"
	OutcomeException     = "exception"      // uncaught throw, no default export, non-Response return
	OutcomeLimitExceeded = "limit_exceeded" // CPU or memory limit
	OutcomeTimeout       = "timeout"        // wall-clock limit
	OutcomeBootError     = "boot_error"     // module failed to load
	OutcomeQuotaExceeded = "quota_exceeded" // org's daily request quota
	OutcomeCanceled      = "canceled"       // visitor went away
	OutcomeError         = "error"          // runtime-side failure
)

var levelRank = map[string]int{LevelDebug: 0, LevelInfo: 1, LevelWarn: 2, LevelError: 3}

// ValidLevel reports whether l is a known level.
func ValidLevel(l string) bool { _, ok := levelRank[l]; return ok }

// Entry is one stored line: a console line (kind "log") or an invocation
// record (kind "request", with the request fields set).
type Entry struct {
	ID           int64  `json:"id"`
	TS           int64  `json:"ts"` // unix ms
	AppID        string `json:"appId"`
	OrgID        string `json:"-"`
	DeploymentID string `json:"deploymentId,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
	Kind         string `json:"kind"`
	Level        string `json:"level"`
	Message      string `json:"message,omitempty"`
	Method       string `json:"method,omitempty"`
	Path         string `json:"path,omitempty"`
	Status       int    `json:"status,omitempty"`
	WallMs       int64  `json:"wallMs,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
}

// Lookup returns an app's org and whether its logs are on.
type Lookup func(ctx context.Context, appID string) (orgID string, enabled bool, err error)

// Service records, stores and serves function logs.
type Service struct {
	st     *store.Store
	lookup Lookup
	now    func() time.Time

	KeepPerApp int
	MaxAge     time.Duration
	// Heartbeat is the live tail's keep-alive interval (Cloudflare Tunnel
	// drops streams idle for ~100 s; browsers and proxies vary).
	Heartbeat time.Duration

	mu      sync.Mutex
	nextID  int64
	pending []Entry
	lost    int64 // entries dropped because the buffer was full
	// lines counts console lines per request id (or per app for lines
	// outside requests) in two one-minute generations.
	lines, prevLines map[string]int
	linesAt          time.Time
	touched          map[string]bool
	subs             map[string]map[*sub]struct{}
}

// New reads the highest stored id so ids keep growing across restarts.
func New(ctx context.Context, st *store.Store, lookup Lookup) (*Service, error) {
	s := &Service{st: st, lookup: lookup, now: time.Now, KeepPerApp: DefaultKeepPerApp, MaxAge: DefaultMaxAge,
		Heartbeat: 15 * time.Second, lines: map[string]int{}, prevLines: map[string]int{},
		touched: map[string]bool{}, subs: map[string]map[*sub]struct{}{}}
	if err := st.DB().QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM fn_logs`).Scan(&s.nextID); err != nil {
		return nil, err
	}
	s.linesAt = s.now()
	return s, nil
}

// NewRequestID returns a random id for one invocation (16 hex chars).
func NewRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// RequestRecord describes one finished invocation.
type RequestRecord struct {
	AppID, OrgID, DeploymentID, RequestID string
	Method, Path                          string
	Status                                int
	Start                                 time.Time
	WallMs                                int64
	Outcome                               string
	Message                               string
}

// Request records an invocation. The gateway calls it only for apps with
// logs on (it already holds the app row). Paths are stored without the
// query string, which often carries tokens.
func (s *Service) Request(r RequestRecord) {
	if r.Outcome == "" {
		r.Outcome = OutcomeOK
	}
	level := LevelInfo
	switch {
	case r.Outcome != OutcomeOK && r.Outcome != OutcomeCanceled, r.Status >= 500:
		level = LevelError
	case r.Status >= 400:
		level = LevelWarn
	}
	path := r.Path
	if len(path) > 1024 {
		path = truncate(path, 1024)
	}
	s.add(Entry{TS: r.Start.UnixMilli(), AppID: r.AppID, OrgID: r.OrgID, DeploymentID: r.DeploymentID,
		RequestID: r.RequestID, Kind: KindRequest, Level: level, Message: r.Message, Method: r.Method, Path: path,
		Status: r.Status, WallMs: r.WallMs, Outcome: r.Outcome})
}

// Line is one console line reported by the runtime's event worker.
type Line struct {
	AppID, DeploymentID, RequestID string
	Level                          string
	Message                        string
	TS                             int64 // unix ms; 0 = now
}

// Console records a console line if the app's logs are on.
func (s *Service) Console(ctx context.Context, l Line) {
	if l.AppID == "" {
		return
	}
	orgID, on, err := s.lookup(ctx, l.AppID)
	if err != nil || !on {
		return
	}
	if !ValidLevel(l.Level) {
		l.Level = LevelInfo
	}
	ts := l.TS
	if ts <= 0 {
		ts = s.now().UnixMilli()
	}
	key := "r:" + l.RequestID
	if l.RequestID == "" {
		key = "a:" + l.AppID
	}
	s.mu.Lock()
	if now := s.now(); now.Sub(s.linesAt) >= time.Minute {
		s.prevLines, s.lines, s.linesAt = s.lines, map[string]int{}, now
	}
	n := s.lines[key] + s.prevLines[key]
	if n >= MaxLinesPerRequest+slack {
		s.mu.Unlock()
		return
	}
	s.lines[key]++
	s.mu.Unlock()
	s.add(Entry{TS: ts, AppID: l.AppID, OrgID: orgID, DeploymentID: l.DeploymentID, RequestID: l.RequestID,
		Kind: KindLog, Level: l.Level, Message: l.Message})
}

// truncate cuts s to at most n bytes on a rune boundary and says so.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "… [truncated]"
}

func (s *Service) add(e Entry) {
	e.Message = truncate(strings.ToValidUTF8(e.Message, "�"), MaxMessageBytes)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) >= maxPending {
		s.lost++
		return
	}
	s.nextID++
	e.ID = s.nextID
	s.pending = append(s.pending, e)
	for sb := range s.subs[e.AppID] {
		sb.send(e)
	}
}

// Run flushes every second and prunes every minute until ctx ends, then
// flushes once more.
func (s *Service) Run(ctx context.Context) {
	flush := time.NewTicker(time.Second)
	prune := time.NewTicker(time.Minute)
	defer flush.Stop()
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := s.Flush(context.Background()); err != nil {
				slog.Warn("function logs final flush", "err", err)
			}
			return
		case <-flush.C:
			if err := s.Flush(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("function logs flush", "err", err)
			}
		case <-prune.C:
			if err := s.Prune(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("function logs prune", "err", err)
			}
		}
	}
}

// Flush writes buffered entries. On failure they go back to the buffer.
func (s *Service) Flush(ctx context.Context) error {
	s.mu.Lock()
	batch := s.pending
	s.pending = nil
	lost := s.lost
	s.lost = 0
	s.mu.Unlock()
	if lost > 0 {
		slog.Warn("function logs dropped: buffer full", "entries", lost)
	}
	if len(batch) == 0 {
		return nil
	}
	err := s.st.WriteQuiet(ctx, func(tx store.Tx) error {
		for _, e := range batch {
			if _, err := tx.ExecContext(ctx, `INSERT INTO fn_logs (id, app_id, org_id, deployment_id, request_id, ts,
				kind, level, message, method, path, status, wall_ms, outcome) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				e.ID, e.AppID, e.OrgID, e.DeploymentID, e.RequestID, e.TS, e.Kind, e.Level, e.Message, e.Method, e.Path,
				e.Status, e.WallMs, e.Outcome); err != nil {
				return err
			}
		}
		return nil
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.pending = append(batch, s.pending...)
		if over := len(s.pending) - maxPending; over > 0 {
			s.pending = s.pending[over:]
			s.lost += int64(over)
		}
		return err
	}
	for _, e := range batch {
		s.touched[e.AppID] = true
	}
	return nil
}

// Prune keeps each recently written app's newest KeepPerApp entries, drops
// entries older than MaxAge, and removes logs of apps deleted meanwhile.
func (s *Service) Prune(ctx context.Context) error {
	s.mu.Lock()
	apps := s.touched
	s.touched = map[string]bool{}
	s.mu.Unlock()
	cutoff := s.now().Add(-s.MaxAge).UnixMilli()
	return s.st.WriteQuiet(ctx, func(tx store.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM fn_logs WHERE ts < ?`, cutoff); err != nil {
			return err
		}
		for app := range apps {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM apps WHERE id = ?`, app).Scan(&exists); err != nil {
				return err
			}
			if exists == 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM fn_logs WHERE app_id = ?`, app); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM fn_logs WHERE app_id = ? AND id <=
				(SELECT id FROM fn_logs WHERE app_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, app, app, s.KeepPerApp); err != nil {
				return err
			}
		}
		return nil
	})
}

// Clear deletes an app's stored and buffered entries.
func (s *Service) Clear(ctx context.Context, appID string) (int64, error) {
	s.mu.Lock()
	kept := s.pending[:0]
	var n int64
	for _, e := range s.pending {
		if e.AppID == appID {
			n++
			continue
		}
		kept = append(kept, e)
	}
	s.pending = kept
	s.mu.Unlock()
	err := s.st.WriteQuiet(ctx, func(tx store.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM fn_logs WHERE app_id = ?`, appID)
		if err != nil {
			return err
		}
		d, err := res.RowsAffected()
		n += d
		return err
	})
	return n, err
}

// Filter selects entries. Zero values mean "any".
type Filter struct {
	Since     int64  // ts >= Since (unix ms)
	After     int64  // id > After (forward cursor)
	Before    int64  // id < Before (backward cursor)
	MinLevel  string // debug < info < warn < error
	Kind      string // log | request
	RequestID string
}

func (f Filter) match(e Entry) bool {
	return (f.Since == 0 || e.TS >= f.Since) && e.ID > f.After && (f.Before == 0 || e.ID < f.Before) &&
		(f.MinLevel == "" || levelRank[e.Level] >= levelRank[f.MinLevel]) &&
		(f.Kind == "" || e.Kind == f.Kind) && (f.RequestID == "" || e.RequestID == f.RequestID)
}

// Query returns up to limit matching entries of an app in id order: the
// newest ones, or with f.After the oldest ones past the cursor. more says
// whether further matches exist in that direction.
func (s *Service) Query(ctx context.Context, appID string, f Filter, limit int) (entries []Entry, more bool, err error) {
	if err := s.Flush(ctx); err != nil {
		return nil, false, err
	}
	q := `SELECT id, ts, app_id, org_id, deployment_id, request_id, kind, level, message, method, path, status, wall_ms, outcome
		FROM fn_logs WHERE app_id = ?`
	args := []any{appID}
	if f.Since > 0 {
		q += ` AND ts >= ?`
		args = append(args, f.Since)
	}
	if f.After > 0 {
		q += ` AND id > ?`
		args = append(args, f.After)
	}
	if f.Before > 0 {
		q += ` AND id < ?`
		args = append(args, f.Before)
	}
	if f.MinLevel != "" && f.MinLevel != LevelDebug {
		var lv []string
		for l, r := range levelRank {
			if r >= levelRank[f.MinLevel] {
				lv = append(lv, "'"+l+"'")
			}
		}
		q += ` AND level IN (` + strings.Join(lv, ",") + `)`
	}
	if f.Kind != "" {
		q += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.RequestID != "" {
		q += ` AND request_id = ?`
		args = append(args, f.RequestID)
	}
	asc := f.After > 0
	if asc {
		q += ` ORDER BY id ASC LIMIT ?`
	} else {
		q += ` ORDER BY id DESC LIMIT ?`
	}
	args = append(args, limit+1)
	rows, err := s.st.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	entries = []Entry{}
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.TS, &e.AppID, &e.OrgID, &e.DeploymentID, &e.RequestID, &e.Kind, &e.Level,
			&e.Message, &e.Method, &e.Path, &e.Status, &e.WallMs, &e.Outcome); err != nil {
			return nil, false, err
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(entries) > limit {
		entries, more = entries[:limit], true
	}
	if !asc {
		for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
			entries[i], entries[j] = entries[j], entries[i]
		}
	}
	return entries, more, nil
}

// sub is one live tail.
type sub struct {
	ch      chan Entry
	mu      sync.Mutex
	dropped int64
}

// send never blocks the recorder: a tail that can't keep up loses entries
// and is told how many.
func (sb *sub) send(e Entry) {
	select {
	case sb.ch <- e:
	default:
		sb.mu.Lock()
		sb.dropped++
		sb.mu.Unlock()
	}
}

func (sb *sub) takeDropped() int64 {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	n := sb.dropped
	sb.dropped = 0
	return n
}

func (s *Service) subscribe(appID string) *sub {
	sb := &sub{ch: make(chan Entry, 512)}
	s.mu.Lock()
	if s.subs[appID] == nil {
		s.subs[appID] = map[*sub]struct{}{}
	}
	s.subs[appID][sb] = struct{}{}
	s.mu.Unlock()
	return sb
}

func (s *Service) unsubscribe(appID string, sb *sub) {
	s.mu.Lock()
	delete(s.subs[appID], sb)
	if len(s.subs[appID]) == 0 {
		delete(s.subs, appID)
	}
	s.mu.Unlock()
}
