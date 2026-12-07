package index

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Per-connection settings: every pooled connection enforces foreign keys and waits on locks.
const pragmas = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"

// Open opens the SQLite database at path, creating the file if it does not exist.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if strings.Contains(path, "?") {
		return nil, errors.New("index: database path must not contain '?'")
	}
	db, err := sql.Open("sqlite", path+pragmas)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
