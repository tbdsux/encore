package index

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

// The package scripts run this with CGO_ENABLED=0: FTS5 must come from the pure-Go driver.
func TestFTS5Trigram(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.ExecContext(ctx, `CREATE VIRTUAL TABLE trigram_fts USING fts5(title, artist, tokenize = 'trigram')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO trigram_fts (title, artist) VALUES
		('Bohemian Rhapsody', 'Queen'), ('Dancing Queen', 'ABBA'), ('Africa', 'Toto')`); err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(ctx, `SELECT title FROM trigram_fts WHERE trigram_fts MATCH ? ORDER BY title`, "queen")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Bohemian Rhapsody", "Dancing Queen"}; !slices.Equal(titles, want) {
		t.Errorf("MATCH queen = %q, want %q", titles, want)
	}
}

func TestOpenRejectsQueryInPath(t *testing.T) {
	if _, err := Open(t.Context(), filepath.Join(t.TempDir(), "a?b.db")); err == nil {
		t.Error("Open accepted a path with '?'")
	}
}

// Migration 4 keeps version 3 catalog rows as pack entries (user 0).
func TestMigration4(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "encore.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		migrations[0], migrations[1], migrations[2], `PRAGMA user_version = 3`,
		`INSERT INTO catalog (id, title, artist, entry, song_id) VALUES ('a-b', 'B', 'A', '{}', 's1')`,
	} {
		if _, err := old.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	_ = old.Close()

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var songID string
	var user int
	if err := db.QueryRowContext(ctx, `SELECT song_id, user FROM catalog WHERE id = 'a-b'`).Scan(&songID, &user); err != nil || songID != "s1" || user != 0 {
		t.Errorf("migrated entry = %q %d %v, want s1 0", songID, user, err)
	}
}
