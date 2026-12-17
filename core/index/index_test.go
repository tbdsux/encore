package index

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// Migration 9 saves the packs the user made, and My songs, as pack files beside the database
// before it drops the catalog.
func TestMigration9(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "encore.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range append(migrations[:8:8],
		`PRAGMA user_version = 8`,
		`INSERT INTO user_packs (id, title) VALUES ('p1', 'Friday Night!'), ('p2', 'Empty')`,
		`INSERT INTO catalog (id, title, artist, entry) VALUES
			('a', 'Africa', 'Toto', '{"year":1982,"genres":["Rock"],"duet":false,"packs":["80s","p1"]}'),
			('b', 'Islands in the Stream', 'Kenny Rogers', '{"genres":[],"language":"en","duet":true,"packs":["p1","mine"]}'),
			('c', 'Curated Only', 'Someone', '{"genres":[],"duet":false,"packs":["80s"]}')`,
	) {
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
	if _, err := db.ExecContext(ctx, `SELECT 1 FROM catalog`); err == nil {
		t.Error("the catalog table outlived migration 9")
	}
	read := func(name string) packFile {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "packs", name))
		if err != nil {
			t.Fatal(err)
		}
		var f packFile
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	friday := read("friday-night.json")
	want := []packSong{
		{Title: "Islands in the Stream", Artist: "Kenny Rogers", Genres: []string{}, Language: "en", Duet: true},
		{Title: "Africa", Artist: "Toto", Year: 1982, Genres: []string{"Rock"}},
	}
	if friday.Title != "Friday Night!" || !reflect.DeepEqual(friday.Songs, want) {
		t.Errorf("friday-night.json = %+v, want its two songs by artist", friday)
	}
	if mine := read("my-songs.json"); len(mine.Songs) != 1 || mine.Songs[0].Title != "Islands in the Stream" {
		t.Errorf("my-songs.json = %+v", mine)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "packs")); len(entries) != 2 {
		t.Errorf("packs folder holds %d files, want 2 (no file for the empty pack)", len(entries))
	}
}

func TestFolders(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, s := range []Song{
		{ID: "a", Path: "/music/a.mp3", Manifest: []byte(`{}`)},
		{ID: "b", Path: "/music/sub/b.mp3", Manifest: []byte(`{}`)},
		{ID: "c", Path: "/music2/c.mp3", Manifest: []byte(`{}`)},
		{ID: "d", Path: "/drive/d.mp3", Manifest: []byte(`{}`)},
	} {
		if err := PutSong(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/music", "/drive"} {
		if added, err := AddFolder(ctx, db, p); err != nil || !added {
			t.Fatalf("AddFolder(%s) = %v, %v", p, added, err)
		}
	}
	if added, err := AddFolder(ctx, db, "/music"); err != nil || added {
		t.Errorf("AddFolder twice = %v, %v; want false", added, err)
	}
	if got, err := Folders(ctx, db); err != nil || !slices.Equal(got, []string{"/drive", "/music"}) {
		t.Errorf("Folders = %q, %v", got, err)
	}
	if n, err := CountSongsUnder(ctx, db, "/music"); err != nil || n != 2 {
		t.Errorf("CountSongsUnder(/music) = %d, %v; want 2, not /music2's", n, err)
	}
	if ids, err := SongIDsUnder(ctx, db, "/music"); err != nil || len(ids) != 2 || !ids["a"] || !ids["b"] {
		t.Errorf("SongIDsUnder(/music) = %v, %v", ids, err)
	}
	if err := DeleteSongsOutside(ctx, db, []string{"/music", "/drive"}); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSong(ctx, db, "c"); err == nil {
		t.Error("DeleteSongsOutside kept a song in no folder")
	}
	if removed, err := RemoveFolder(ctx, db, "/drive"); err != nil || !removed {
		t.Errorf("RemoveFolder = %v, %v", removed, err)
	}
	if _, err := GetSong(ctx, db, "d"); err == nil {
		t.Error("RemoveFolder kept its songs")
	}
	if found, _ := SearchSongs(ctx, db, "", Filter{}, 10); len(found) != 2 {
		t.Errorf("library holds %d songs after the removals, want 2", len(found))
	}
	if removed, err := RemoveFolder(ctx, db, "/nowhere"); err != nil || removed {
		t.Errorf("RemoveFolder(unknown) = %v, %v; want false", removed, err)
	}
	if UnderAny("/", []string{"/"}) || !UnderAny("/x", []string{"/"}) {
		t.Error("UnderAny mishandles the root folder")
	}
}

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
