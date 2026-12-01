// Package livesync is hoard's live sync feed: a snapshot plus an SSE tail of
// the trigger-fed `changes` log, filtered to what the caller may see. Panels
// turn each shape into a TanStack DB collection (packages/sync).
//
// The log is used as a list of row pointers. For every logged key the feed
// re-reads the current row through the shape's loader, with the caller's
// scope, and sends either the row (upsert) or a delete. Visibility rules
// (pending-only invitations, unrevoked keys, joined user names) therefore
// live in one SQL query per shape and apply to snapshots and changes alike.
package livesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hoard.sharath.page/server/internal/auth"
	"hoard.sharath.page/server/internal/store"
)

// Kind says whose rows a shape holds and who may read it.
type Kind int

const (
	// KindOrg: rows of the caller's active org; any member.
	KindOrg Kind = iota
	// KindOrgAdmin: rows of the caller's active org; org admins only.
	KindOrgAdmin
	// KindUser: rows about the caller as a user (across orgs).
	KindUser
	// KindPlatform: platform-wide rows; platform admins on a session only.
	KindPlatform
)

// Scope is the resolved reader of a shape. It comes only from the session or
// API key, never from the request.
type Scope struct {
	Kind   Kind
	UserID string
	OrgID  string
	Role   string
}

// orgScoped reports whether the change log is filtered by org_id.
func (s Scope) orgScoped() bool { return s.Kind == KindOrg || s.Kind == KindOrgAdmin }

// fingerprint changes whenever what the caller may see could change: a new
// user, another active org, a role change. Streams compare it on every wake
// and send must-refetch on a mismatch; clients send the snapshot's value back
// so a stream never continues a snapshot taken under another scope.
func (s Scope) fingerprint() string {
	switch s.Kind {
	case KindUser:
		return "u:" + s.UserID
	case KindPlatform:
		return "p:" + s.UserID
	default:
		return "o:" + s.UserID + ":" + s.OrgID + ":" + s.Role
	}
}

// authorize maps a principal onto a shape's scope with the same guards the
// REST routes use.
func authorize(k Kind, p *auth.Principal) (Scope, error) {
	switch k {
	case KindOrg:
		org, err := auth.RequireActiveOrg(p)
		if err != nil {
			return Scope{}, err
		}
		return Scope{Kind: k, UserID: p.UserID, OrgID: org, Role: p.Role}, nil
	case KindOrgAdmin:
		org, err := auth.RequireOrgAdmin(p)
		if err != nil {
			return Scope{}, err
		}
		return Scope{Kind: k, UserID: p.UserID, OrgID: org, Role: p.Role}, nil
	case KindUser:
		if err := auth.RequireUser(p); err != nil {
			return Scope{}, err
		}
		return Scope{Kind: k, UserID: p.UserID}, nil
	case KindPlatform:
		if err := auth.RequirePlatformAdmin(p); err != nil {
			return Scope{}, err
		}
		return Scope{Kind: k, UserID: p.UserID}, nil
	}
	return Scope{}, fmt.Errorf("unknown shape kind %d", k)
}

// Change is one `changes` log row.
type Change struct {
	Seq   int64
	OrgID string
	Table string
	Op    string
	RowID string
	Row   json.RawMessage // nil when the trigger logged no row
}

// Relevance says what a change means for a shape.
type Relevance int

const (
	// Skip: the change can't affect the caller's rows.
	Skip Relevance = iota
	// Refresh: re-read the key and send it if visible. A delete is sent only
	// if this stream sent the key before, so keys the caller never saw don't
	// leak (e.g. ids of orgs the user isn't in).
	Refresh
	// Own: the key is the caller's to know; send a delete when it is no
	// longer visible.
	Own
)

// Row is one shape row: its key and its JSON-encodable value.
type Row struct {
	Key   string
	Value any
}

// Loader reads the visible rows of a shape. keys == nil means all rows (the
// snapshot); otherwise only those keys, which may be fewer than asked when
// rows are gone or hidden.
type Loader func(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error)

// Shape is a named, scoped view the feed can serve.
type Shape struct {
	Name string
	Kind Kind
	// Tables lists the `changes.tbl` values that can affect rows.
	Tables []string
	// Route maps a change to the key to re-read. Nil means (row_id, Own),
	// right for tables keyed like the shape.
	Route func(c Change, s Scope) (key string, rel Relevance)
	Load  Loader
}

func (sh Shape) route(c Change, s Scope) (string, Relevance) {
	if sh.Route == nil {
		return c.RowID, Own
	}
	return sh.Route(c, s)
}

// OrgSQL builds an org-scoped shape over one synced table whose triggers log
// org_id and row_id = the shape key. query selects (key, JSON row), takes the
// org id as its first placeholder and holds one %s where the feed puts its
// key filter on keyCol. One line per table, e.g.:
//
//	OrgSQL("apps", "apps", "id", `SELECT id, json_object('id', id, 'name', name) FROM apps WHERE org_id = ? AND %s ORDER BY name`)
func OrgSQL(name, table, keyCol, query string) Shape {
	return Shape{
		Name:   name,
		Kind:   KindOrg,
		Tables: []string{table},
		Load: func(ctx context.Context, q store.Q, s Scope, keys []string) ([]Row, error) {
			return loadKeys(keys, func(filter string, args []any) ([]Row, error) {
				rows, err := q.QueryContext(ctx, fmt.Sprintf(query, filter), append([]any{s.OrgID}, args...)...)
				if err != nil {
					return nil, err
				}
				defer rows.Close()
				var out []Row
				for rows.Next() {
					var key, js string
					if err := rows.Scan(&key, &js); err != nil {
						return nil, err
					}
					out = append(out, Row{key, json.RawMessage(js)})
				}
				return out, rows.Err()
			}, keyCol)
		},
	}
}

// maxKeysPerQuery keeps IN lists well under SQLite's variable limit.
const maxKeysPerQuery = 500

// loadKeys runs query once for all rows (keys == nil) or once per chunk of
// keys, passing the SQL filter on col and its arguments.
func loadKeys(keys []string, query func(filter string, args []any) ([]Row, error), col string) ([]Row, error) {
	if keys == nil {
		return query("1 = 1", nil)
	}
	var out []Row
	for len(keys) > 0 {
		n := min(len(keys), maxKeysPerQuery)
		args := make([]any, n)
		for i, k := range keys[:n] {
			args[i] = k
		}
		rows, err := query(col+" IN ("+strings.TrimSuffix(strings.Repeat("?, ", n), ", ")+")", args)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		keys = keys[n:]
	}
	return out, nil
}

// Errors the API maps to HTTP responses before a stream starts.
var (
	ErrUnknownShape = errors.New("unknown sync shape")
	ErrBadOffset    = errors.New("offset must be a non-negative integer")
)
