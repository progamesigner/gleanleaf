package engine

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/lib/pq"
	"github.com/mattn/go-sqlite3"
)

type Store struct {
	*sql.DB
	postgres bool
}

const initial = `
CREATE TABLE feeds (
 id AUTO_ID, title TEXT NOT NULL, url TEXT NOT NULL, kind TEXT NOT NULL,
 selector TEXT NOT NULL, folder TEXT NOT NULL, minutes INTEGER NOT NULL,
 checked TEXT NOT NULL DEFAULT '', success TEXT NOT NULL DEFAULT '',
 failure TEXT NOT NULL DEFAULT '', next_due BIGINT NOT NULL DEFAULT 0,
 UNIQUE(url,kind,selector)
);
CREATE TABLE articles (
 id AUTO_ID, feed_id BIGINT NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
 uid TEXT NOT NULL, title TEXT NOT NULL, url TEXT NOT NULL, content TEXT NOT NULL,
 published TEXT NOT NULL, is_read BOOLEAN NOT NULL DEFAULT FALSE,
 starred BOOLEAN NOT NULL DEFAULT FALSE, UNIQUE(feed_id,uid)
);
CREATE INDEX by_feed ON articles(feed_id,id);
CREATE INDEX unread ON articles(feed_id) WHERE NOT is_read;
CREATE TABLE empty_folders (path TEXT PRIMARY KEY);
CREATE TABLE devices (id AUTO_ID, name TEXT NOT NULL, digest TEXT UNIQUE NOT NULL, created TEXT NOT NULL);
CREATE TABLE jobs (
 feed_id BIGINT PRIMARY KEY REFERENCES feeds(id) ON DELETE CASCADE,
 available BIGINT NOT NULL, lease TEXT NOT NULL DEFAULT '', attempts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX due ON jobs(available);
CREATE TABLE changes (
 seq AUTO_ID, entity TEXT NOT NULL, target BIGINT NOT NULL, deleted BOOLEAN NOT NULL,
 UNIQUE(entity,target)
);`

func Open(ctx context.Context, path string) (*Store, error) {
	pg := strings.HasPrefix(path, "postgres://") || strings.HasPrefix(path, "postgresql://")
	driver := "postgres"
	if !pg {
		driver = "sqlite3"
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		u := url.URL{Scheme: "file", Path: abs}
		path = u.String() + "?_busy_timeout=10000&_foreign_keys=on&_journal_mode=WAL&_synchronous=FULL"
	}
	db, err := sql.Open(driver, path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if !pg {
		db.SetMaxOpenConns(1)
	}
	s := &Store{db, pg}
	// WAL setup and a deferred transaction upgrade can return SQLITE_BUSY without waiting.
	deadline := time.Now().Add(10 * time.Second)
	for {
		err = s.migrate(ctx)
		var sqlite sqlite3.Error
		if !errors.As(err, &sqlite) || sqlite.Code != sqlite3.ErrBusy || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			db.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	migrations := []string{initial}
	var version int
	const readVersion = "SELECT version FROM schema_version WHERE singleton=1"
	if !s.postgres && s.QueryRowContext(ctx, readVersion).Scan(&version) == nil && version == len(migrations) {
		return nil
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	identity := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if s.postgres {
		identity = "BIGSERIAL PRIMARY KEY"
		if _, err = tx.Exec("SELECT pg_advisory_xact_lock(173019031)"); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS schema_version (singleton INTEGER PRIMARY KEY,version INTEGER NOT NULL);
 INSERT INTO schema_version VALUES (1,0) ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	if err = tx.QueryRow(readVersion).Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(migrations) {
		return errors.New("unsupported database version")
	}
	for _, migration := range migrations[version:] {
		if _, err = tx.Exec(strings.ReplaceAll(migration, "AUTO_ID", identity)); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE schema_version SET version=version+1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Writers take the same lock before allocating sync cursors so commit order matches cursor order.
func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	lock := "UPDATE schema_version SET version=version WHERE singleton=1"
	if s.postgres {
		lock = "SELECT singleton FROM schema_version WHERE singleton=1 FOR UPDATE"
	}
	if _, err = tx.Exec(lock); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

const upsertChange = ` ON CONFLICT(entity,target) DO UPDATE SET seq=excluded.seq,deleted=excluded.deleted`

func changed(tx *sql.Tx, entity string, id int64, deleted bool) error {
	_, err := tx.Exec("INSERT INTO changes(entity,target,deleted) VALUES($1,$2,$3)"+upsertChange, entity, id, deleted)
	return err
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

type scanner interface{ Scan(...any) error }

func collect[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		item, e := scan(rows)
		if e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
