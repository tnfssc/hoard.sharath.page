// Package store is hoard's hand-written data access. Reads go straight to the
// pool; every write runs through Store.Write, which serializes writers so the
// trigger-fed `changes` log is commit-ordered, and returns the log position
// (txid) the sync feed will reach once the write is visible.
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

// Q is satisfied by *sql.DB and *sql.Tx so helpers work in and out of writes.
type Q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Tx is the transaction handed to Write callbacks.
type Tx = *sql.Tx

type Store struct {
	db  *sql.DB
	wmu sync.Mutex

	cmu     sync.Mutex
	changed chan struct{}
	now     func() time.Time
}

func New(db *sql.DB) *Store {
	return &Store{db: db, changed: make(chan struct{}), now: time.Now}
}

// DB exposes the pool for reads.
func (s *Store) DB() *sql.DB { return s.db }

// Now is the store clock in unix milliseconds.
func (s *Store) Now() int64 { return s.now().UnixMilli() }

// Changed returns a channel closed after the next committed write. Sync
// handlers wait on it, then re-read `changes` past their offset.
func (s *Store) Changed() <-chan struct{} {
	s.cmu.Lock()
	defer s.cmu.Unlock()
	return s.changed
}

func (s *Store) notify() {
	s.cmu.Lock()
	close(s.changed)
	s.changed = make(chan struct{})
	s.cmu.Unlock()
}

// Write runs fn in a serialized transaction. txid is max(changes.seq) after
// fn, read inside the same transaction.
func (s *Store) Write(ctx context.Context, fn func(tx Tx) error) (txid int64, err error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return 0, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM changes`).Scan(&txid); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, mapErr(err)
	}
	s.notify()
	return txid, nil
}

// WriteQuiet runs fn in a serialized transaction like Write but does not wake
// sync streams. Only for tables outside the change log (function logs), whose
// write rate would otherwise make every open stream re-check the log.
func (s *Store) WriteQuiet(ctx context.Context, fn func(tx Tx) error) (err error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return mapErr(tx.Commit())
}

// mapErr turns driver-specific constraint errors into ErrConflict. Both
// tursogo and modernc report SQLite's message text.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrConflict
	}
	return err
}

func exec(ctx context.Context, q Q, query string, args ...any) error {
	_, err := q.ExecContext(ctx, query, args...)
	return mapErr(err)
}

// execOne runs an UPDATE/DELETE that must hit exactly one row.
func execOne(ctx context.Context, q Q, query string, args ...any) error {
	res, err := q.ExecContext(ctx, query, args...)
	if err != nil {
		return mapErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func nullInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}
