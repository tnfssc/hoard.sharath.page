package livesync

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"hoard.sharath.page/server/internal/store"
)

// head is the newest committed log position. Writes are serialized, so every
// seq <= head is committed and visible once head is.
func head(ctx context.Context, q store.Q) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM changes`).Scan(&n)
	return n, err
}

// compactedThrough is the highest seq retention removed. A client whose
// offset is below it may have missed changes.
func compactedThrough(ctx context.Context, q store.Q) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT compacted_through FROM sync_state WHERE id = 1`).Scan(&n)
	return n, err
}

const pageSize = 1000

// changesAfter reads the changes in (from, to] for the shape's tables, in
// seq order, restricted to the scope's org for org shapes.
func changesAfter(ctx context.Context, q store.Q, sh Shape, s Scope, from, to int64) ([]Change, error) {
	var out []Change
	tables := strings.TrimSuffix(strings.Repeat("?, ", len(sh.Tables)), ", ")
	for from < to {
		args := []any{from, to}
		where := `seq > ? AND seq <= ? AND tbl IN (` + tables + `)`
		for _, t := range sh.Tables {
			args = append(args, t)
		}
		if s.orgScoped() {
			where += ` AND org_id = ?`
			args = append(args, s.OrgID)
		}
		args = append(args, pageSize)
		rows, err := q.QueryContext(ctx, `SELECT seq, org_id, tbl, op, row_id, row_json FROM changes
			WHERE `+where+` ORDER BY seq LIMIT ?`, args...)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			var c Change
			var row sql.NullString
			if err := rows.Scan(&c.Seq, &c.OrgID, &c.Table, &c.Op, &c.RowID, &row); err != nil {
				rows.Close()
				return nil, err
			}
			if row.Valid {
				c.Row = []byte(row.String)
			}
			out = append(out, c)
			from = c.Seq
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if n < pageSize {
			break
		}
	}
	return out, nil
}

// Retention bounds the change log. Whichever limit cuts more wins; the newest
// change is always kept so head never moves backwards.
type Retention struct {
	KeepFor  time.Duration
	KeepRows int64
}

// DefaultRetention keeps a week, capped at 100k changes. A client offline for
// longer reloads its snapshots (must-refetch), which is cheap for
// control-plane data.
var DefaultRetention = Retention{KeepFor: 7 * 24 * time.Hour, KeepRows: 100_000}

// Compact records a checkpoint of the log head and deletes changes older than
// the retention allows. It runs through store.Write like every other write.
func Compact(ctx context.Context, st *store.Store, r Retention, now time.Time) (through int64, err error) {
	_, err = st.Write(ctx, func(tx store.Tx) error {
		h, err := head(ctx, tx)
		if err != nil {
			return err
		}
		through, err = compactedThrough(ctx, tx)
		if err != nil {
			return err
		}
		at := now.UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_checkpoints (at, seq) VALUES (?, ?)
			ON CONFLICT (at) DO UPDATE SET seq = excluded.seq`, at, h); err != nil {
			return err
		}
		cutoff := now.Add(-r.KeepFor).UnixMilli()
		var aged sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(seq) FROM sync_checkpoints WHERE at <= ?`, cutoff).Scan(&aged); err != nil {
			return err
		}
		cut := max(aged.Int64, h-r.KeepRows)
		cut = min(cut, h-1)
		if cut > through {
			if _, err := tx.ExecContext(ctx, `DELETE FROM changes WHERE seq <= ?`, cut); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE sync_state SET compacted_through = ? WHERE id = 1`, cut); err != nil {
				return err
			}
			through = cut
		}
		// Keep the newest checkpoint past the window; older ones can't matter.
		_, err = tx.ExecContext(ctx, `DELETE FROM sync_checkpoints
			WHERE at < (SELECT COALESCE(MAX(at), 0) FROM sync_checkpoints WHERE at <= ?)`, cutoff)
		return err
	})
	return through, err
}
