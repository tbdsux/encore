package index

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestSongs(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	for _, s := range []Song{
		{ID: "1", Path: "/m/queen.mp3", Title: "Bohemian Rhapsody", Artist: "Queen", Manifest: []byte(`"bohemian"`)},
		{ID: "2", Path: "/m/abba.mp3", Title: "Dancing Queen", Artist: "ABBA", Manifest: []byte(`"dancing"`)},
		{
			ID: "3", Path: "/m/toto.mp3", Title: "Africa", Artist: "Toto", Album: "Toto IV", Manifest: []byte(`"africa"`),
			Lyrics: "[00:01.00]drums", LyricsWords: "I hear the drums echoing tonight",
		},
	} {
		if err := PutSong(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	search := func(q string) []string {
		t.Helper()
		got, err := SearchSongs(ctx, db, q, 10)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, m := range got {
			names = append(names, string(m))
		}
		slices.Sort(names)
		return names
	}

	for q, want := range map[string][]string{
		"":                 {`"africa"`, `"bohemian"`, `"dancing"`},
		"que":              {`"bohemian"`, `"dancing"`},
		"queen boh":        {`"bohemian"`},
		"toto iv":          {`"africa"`},
		"echoing":          {`"africa"`},   // a lyric snippet
		"bohemain rapsody": {`"bohemian"`}, // typos
		"qeen":             {`"bohemian"`, `"dancing"`},
		"zzz":              nil,
		"africa qeen":      {`"africa"`}, // one word mistyped: only the close song
		`"x OR`:            nil,          // FTS syntax in user input is literal, not an error
	} {
		if got := search(q); !slices.Equal(got, want) {
			t.Errorf("SearchSongs(%q) = %q, want %q", q, got, want)
		}
	}

	// Rescanning a changed file replaces its row and search entry.
	if err := PutSong(ctx, db, Song{ID: "1", Path: "/m/queen.mp3", Title: "Radio Ga Ga", Artist: "Queen", Size: 9, Manifest: []byte(`"radio"`)}); err != nil {
		t.Fatal(err)
	}
	if got := search("bohemian"); got != nil {
		t.Errorf("old title still found: %q", got)
	}
	if stamps, err := SongStamps(ctx, db); err != nil || stamps["/m/queen.mp3"] != (Stamp{ID: "1", Size: 9}) {
		t.Errorf("SongStamps = %v, %v", stamps, err)
	}

	if err := DeleteSong(ctx, db, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSong(ctx, db, "1"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetSong after delete = %v, want sql.ErrNoRows", err)
	}
	if s, err := GetSong(ctx, db, "3"); err != nil || s.Path != "/m/toto.mp3" || string(s.Manifest) != `"africa"` || s.Lyrics != "[00:01.00]drums" {
		t.Errorf("GetSong(3) = %+v %v", s, err)
	}
}

func TestLyricsCache(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if _, ok, err := CachedLyrics(ctx, db, "k"); ok || err != nil {
		t.Errorf("empty cache answered: %v %v", ok, err)
	}
	for _, key := range []string{"found", "none"} {
		lyrics := map[string]string{"found": "[00:01.00]drums"}[key]
		if err := CacheLyrics(ctx, db, key, lyrics); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := CachedLyrics(ctx, db, key); !ok || err != nil || got != lyrics {
			t.Errorf("CachedLyrics(%q) = %q %v %v", key, got, ok, err)
		}
	}
	// A lookup that found nothing goes stale after a week; found lyrics never do.
	if _, err := db.ExecContext(ctx, `UPDATE lyrics_cache SET fetched_at = 0`); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := CachedLyrics(ctx, db, "none"); ok {
		t.Error("a week-old miss is still cached")
	}
	if _, ok, _ := CachedLyrics(ctx, db, "found"); !ok {
		t.Error("old lyrics dropped from the cache")
	}
}

func TestMigrateDropsPreVersioningTables(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "encore.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE songs (id TEXT PRIMARY KEY, path TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := PutSong(ctx, db, Song{ID: "1", Path: "/a.mp3", Manifest: []byte(`{}`), Lyrics: "x"}); err != nil {
		t.Errorf("PutSong on a migrated database: %v", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(ctx, path); err == nil {
		_ = db.Close()
		t.Error("Open accepted a database from a newer Encore")
	}
}

func TestLyricOffsetOutlivesRescans(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	song := Song{ID: "1", Path: "/m/a.mp3", Title: "A", Manifest: []byte(`{"id":"1","lyricOffsetMs":0}`)}
	if err := PutSong(ctx, db, song); err != nil {
		t.Fatal(err)
	}
	if m, err := SetLyricOffset(ctx, db, "1", -250); err != nil || string(m) != `{"id":"1","lyricOffsetMs":-250}` {
		t.Errorf("SetLyricOffset = %s %v", m, err)
	}
	song.Size = 2 // the file changed: rescanned with a fresh manifest
	if err := PutSong(ctx, db, song); err != nil {
		t.Fatal(err)
	}
	if s, err := GetSong(ctx, db, "1"); err != nil || string(s.Manifest) != `{"id":"1","lyricOffsetMs":-250}` {
		t.Errorf("after rescan = %s %v", s.Manifest, err)
	}
	if _, err := SetLyricOffset(ctx, db, "nope", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("SetLyricOffset(unknown) = %v", err)
	}
}
