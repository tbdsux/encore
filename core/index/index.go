package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Per-connection settings: every pooled connection enforces foreign keys and waits on locks.
// _txlock=immediate takes the write lock at BEGIN: a transaction that reads before it writes
// would otherwise fail with SQLITE_BUSY, without waiting, when another writer got in between.
const pragmas = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"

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
	// 2: the persisted job queue (downloads and AI upgrades) and the song catalog.
	`CREATE TABLE jobs (
		id         TEXT PRIMARY KEY,
		type       TEXT NOT NULL,             -- offline_download | ai_upgrade
		status     TEXT NOT NULL,             -- queued | running | done | failed
		song_id    TEXT NOT NULL DEFAULT '',
		catalog_id TEXT NOT NULL DEFAULT '',
		error      TEXT NOT NULL DEFAULT '',
		priority   INTEGER NOT NULL DEFAULT 0, -- higher runs first (upgrade-now)
		created_at INTEGER NOT NULL,           -- unix nanoseconds
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX jobs_queue ON jobs (type, status, priority DESC, created_at);
	CREATE TABLE catalog (
		id       TEXT PRIMARY KEY,    -- slug of artist and title, stable across packs and releases
		title    TEXT NOT NULL,
		artist   TEXT NOT NULL,
		entry    TEXT NOT NULL,       -- JSON: year, decade, genres, language, duet, packs
		song_id  TEXT NOT NULL DEFAULT '',
		error    TEXT NOT NULL DEFAULT '',  -- why the last fetch found nothing ('' when none)
		unavailable INTEGER NOT NULL DEFAULT 0
	);
	CREATE VIRTUAL TABLE catalog_fts USING fts5(
		id UNINDEXED, title, artist, tokenize = 'unicode61 remove_diacritics 2'
	);`,
	// 3: cancel, retry with backoff and timing (status gains cancelled), and per-target lookups.
	`ALTER TABLE jobs ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;   -- times the job was claimed
	ALTER TABLE jobs ADD COLUMN not_before INTEGER NOT NULL DEFAULT 0; -- unix ns; 0 = now
	ALTER TABLE jobs ADD COLUMN started_at INTEGER NOT NULL DEFAULT 0; -- unix ns of the last claim
	ALTER TABLE jobs ADD COLUMN stops INTEGER NOT NULL DEFAULT 0;      -- crashes and kills during it
	CREATE INDEX jobs_catalog ON jobs (type, catalog_id, created_at);
	CREATE INDEX jobs_song ON jobs (type, song_id, created_at);`,
	// 4: catalog entries the user added (pack mine), which Load keeps when it re-reads the packs.
	`ALTER TABLE catalog ADD COLUMN user INTEGER NOT NULL DEFAULT 0;`,
	// 5: ai_upgrade jobs that only align the lyrics again with the song's stems (a re-sync).
	`ALTER TABLE jobs ADD COLUMN align_only INTEGER NOT NULL DEFAULT 0;`,
	// 6: packs the user made; their songs name them in the catalog entry's packs, as pack mine.
	`CREATE TABLE user_packs (
		id    TEXT PRIMARY KEY,
		title TEXT NOT NULL UNIQUE COLLATE NOCASE
	);`,
	// 7: server settings that outlive a restart, such as the party room's host PIN.
	`CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	// 8: stems and word sync left the app for the ai-separator CLI (tools/ai-separator).
	`DELETE FROM jobs WHERE type = 'ai_upgrade';
	ALTER TABLE jobs DROP COLUMN align_only;`,
	// 9: getting songs left the app for the ksong toolkit (tools/ksong), so its job queue and catalog
	// go (the user's own packs are saved as files first: exportPacks); the music folders the
	// library scans, besides the ones the host is started with, live here now.
	`DROP TABLE jobs;
	DROP TABLE catalog;
	DROP TABLE catalog_fts;
	DROP TABLE user_packs;
	CREATE TABLE folders (
		path TEXT PRIMARY KEY -- absolute
	);`,
}

// beforeMigration[i] runs in migration i's transaction, before it: what it must save from the
// tables that migration drops. It gets the folder the database is in.
var beforeMigration = map[int]func(ctx context.Context, tx *sql.Tx, dir string) error{
	9: exportPacks,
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
	if err := migrate(ctx, db, filepath.Dir(path)); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB, dir string) error {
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
		if before := beforeMigration[version+1]; before != nil {
			if err := before(ctx, tx, dir); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("index: before migration %d: %w", version+1, err)
			}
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
