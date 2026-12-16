package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
			Lyrics: "[00:01.00]drums", LyricsWords: "copper lanterns echoing softly",
		},
	} {
		if err := PutSong(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	search := func(q string) []string {
		t.Helper()
		got, err := SearchSongs(ctx, db, q, Filter{}, 10)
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
	// A folder bundle's manifest.json holds its own nudge: the ai-separator CLI baked it in.
	song.OwnOffset, song.Size = true, 3
	if err := PutSong(ctx, db, song); err != nil {
		t.Fatal(err)
	}
	if s, err := GetSong(ctx, db, "1"); err != nil || string(s.Manifest) != `{"id":"1","lyricOffsetMs":0}` {
		t.Errorf("after rescan of a song with its own nudge = %s %v", s.Manifest, err)
	}
	if _, err := SetLyricOffset(ctx, db, "nope", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("SetLyricOffset(unknown) = %v", err)
	}
}

func TestSearchFilters(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i, m := range []string{
		`{"id":"a","title":"Africa","duetMode":"solo","decade":"1980s","genres":["Rock","Pop"]}`,
		`{"id":"b","title":"Islands in the Stream","duetMode":"duet","decade":"1980s","genres":["Country"]}`,
		`{"id":"c","title":"Shallow","duetMode":"duet","decade":"2010s","genres":["pop"]}`,
		`{"id":"d","title":"Untagged","duetMode":"solo"}`,
	} {
		var s struct{ ID, Title string }
		if err := json.Unmarshal([]byte(m), &s); err != nil {
			t.Fatal(err)
		}
		if err := PutSong(ctx, db, Song{ID: s.ID, Path: fmt.Sprint(i), Title: s.Title, Artist: "x", Manifest: []byte(m)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		q    string
		f    Filter
		want []string
	}{
		{"", Filter{Genre: "POP"}, []string{"a", "c"}},
		{"", Filter{Decade: "1980s"}, []string{"a", "b"}},
		{"", Filter{Duet: true}, []string{"b", "c"}},
		{"", Filter{Decade: "1980s", Duet: true}, []string{"b"}},
		{"shallow", Filter{Decade: "1980s"}, nil},
		{"shalow", Filter{Genre: "pop"}, []string{"c"}}, // typos, filtered too
		{"shalow", Filter{Genre: "rock"}, nil},
	} {
		got, err := SearchSongs(ctx, db, tc.q, tc.f, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range got {
			var s struct{ ID string }
			_ = json.Unmarshal(m, &s)
			ids = append(ids, s.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, tc.want) {
			t.Errorf("SearchSongs(%q, %+v) = %q, want %q", tc.q, tc.f, ids, tc.want)
		}
	}
}

func TestSongBySource(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, s := range []Song{
		{ID: "saved", Path: "/m/saved.ksong", Manifest: []byte(`{"source":{"type":"external_adapter","reference":"https://www.youtube.com/watch?v=abc"}}`)},
		{ID: "local", Path: "/m/local.mp3", Manifest: []byte(`{"source":{"type":"local_folder","reference":"/m/local.mp3"}}`)},
		{ID: "bare", Path: "/m/bare.mp3", Manifest: []byte(`{}`)},
	} {
		if err := PutSong(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := SongBySource(ctx, db, "https://www.youtube.com/watch?v=abc"); err != nil || id != "saved" {
		t.Errorf("SongBySource = %q %v, want saved", id, err)
	}
	for _, ref := range []string{"https://www.youtube.com/watch?v=xyz", ""} {
		if id, err := SongBySource(ctx, db, ref); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("SongBySource(%q) = %q %v, want sql.ErrNoRows", ref, id, err)
		}
	}
}
