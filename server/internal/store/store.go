// Package store is hoard's hand-written SQLite data access. Reads go straight
// to the pool; writes run serialized through Store.Write.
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
	now func() time.Time
}

func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) DB() *sql.DB { return s.db }
func (s *Store) Now() int64  { return s.now().UnixMilli() }

// Write runs fn in a serialized transaction.
func (s *Store) Write(ctx context.Context, fn func(tx Tx) error) (err error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return mapErr(tx.Commit())
}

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
