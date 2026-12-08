package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Per-connection settings: every pooled connection enforces foreign keys and waits on locks.
const pragmas = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"

// migrations[i] moves the schema from user_version i to i+1. Append new ones; never edit one that
// has shipped.
var migrations = []string{
	// 1: the first versioned schema. Tables from before versioning held only what a rescan of the
	// music folder rebuilds, so they are dropped.
	`DROP TABLE IF EXISTS songs;
	DROP TABLE IF EXISTS songs_fts;
	CREATE TABLE songs (
		id       TEXT PRIMARY KEY,
		path     TEXT NOT NULL UNIQUE,
		size     INTEGER NOT NULL,
		mod_time INTEGER NOT NULL,
		title    TEXT NOT NULL,
		artist   TEXT NOT NULL,
		album    TEXT NOT NULL,
		manifest TEXT NOT NULL,
		lyrics   TEXT NOT NULL DEFAULT ''
	);
	CREATE VIRTUAL TABLE songs_fts USING fts5(
		id UNINDEXED, title, artist, album, lyrics, tokenize = 'unicode61 remove_diacritics 2'
	);
	CREATE TABLE lyrics_cache (
		key        TEXT PRIMARY KEY,
		lyrics     TEXT NOT NULL,
		fetched_at INTEGER NOT NULL
	);`,
}

// Open opens the SQLite database at path, creating the file and its tables if they do not exist
// and bringing an older schema up to date.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if strings.Contains(path, "?") {
		return nil, errors.New("index: database path must not contain '?'")
	}
	db, err := sql.Open("sqlite", path+pragmas)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("index: database schema %d is newer than this Encore (%d)", version, len(migrations))
	}
	for ; version < len(migrations); version++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[version]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("index: migration %d: %w", version+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, version+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
