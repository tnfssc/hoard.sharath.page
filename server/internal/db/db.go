// Package db opens hoard's SQLite-family database and applies the embedded
// migrations. All SQL in hoard stays portable SQLite so the driver is a
// one-line choice here: modernc.org/sqlite (default, pure Go) or tursogo
// (DB_DRIVER=turso, the Turso engine). Same file format.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
	_ "turso.tech/database/tursogo"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Driver names accepted by DB_DRIVER.
const (
	DriverTurso  = "turso"
	DriverSQLite = "sqlite"
)

// Open opens the database at a file: URL and runs pending migrations.
// dataDir receives the tursogo native-library cache when TURSO_GO_CACHE_DIR
// is unset (turso only), so read-only root filesystems keep working.
func Open(ctx context.Context, driver, url, dataDir string) (*sql.DB, error) {
	path, ok := strings.CutPrefix(url, "file:")
	if !ok {
		return nil, fmt.Errorf("DATABASE_URL must be a file: URL (remote Turso is not supported yet), got %q", url)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create database dir: %w", err)
	}

	var db *sql.DB
	var err error
	switch driver {
	case DriverTurso:
		if os.Getenv("TURSO_GO_CACHE_DIR") == "" {
			cache := filepath.Join(dataDir, ".cache", "turso")
			if err := os.MkdirAll(cache, 0o750); err != nil {
				return nil, fmt.Errorf("create turso cache dir: %w", err)
			}
			_ = os.Setenv("TURSO_GO_CACHE_DIR", cache)
		}
		db, err = sql.Open("turso", path)
	case DriverSQLite:
		db, err = sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")
	default:
		return nil, fmt.Errorf("DB_DRIVER must be %s or %s, got %q", DriverTurso, DriverSQLite, driver)
	}
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if err := Migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Migrate applies every embedded migration not yet recorded, in name order,
// each inside its own transaction.
func Migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		version := strings.TrimSuffix(filepath.Base(name), ".sql")
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version = ?`, version).Scan(&n); err != nil {
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		if n > 0 {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
			version, time.Now().UnixMilli()); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}
