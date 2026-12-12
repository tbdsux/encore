package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/lyrics"
)

func TestSongs(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(dir, "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	audio := filepath.Join(dir, "Toto - Africa.mp3")
	if err := os.WriteFile(audio, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Toto - Africa.lrc"), []byte("[00:01.00]Tin roofs hum"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"africa","title":"Africa","artist":"Toto","durationMs":295000}`
	if err := index.PutSong(ctx, db, index.Song{ID: "africa", Path: audio, Title: "Africa", Artist: "Toto", Manifest: []byte(manifest)}); err != nil {
		t.Fatal(err)
	}
	star := filepath.Join(dir, "Rush.mp3")
	if err := os.WriteFile(filepath.Join(dir, "Rush.txt"), []byte("#TITLE:Rush\n#MP3:Rush.mp3\n#BPM:150\n: 0 2 4 Hey\nE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "star", Path: star, Title: "Rush", Artist: "Toto", Manifest: []byte(`{"title":"Rush","artist":"Toto","durationMs":1000}`)}); err != nil {
		t.Fatal(err)
	}
	cdgManifest := `{"id":"cdg","title":"Karaoke","artist":"Toto","durationMs":1000,"assets":{"video":{"path":"Karaoke.cdg","mimeType":"application/x-cdg"}}}`
	if err := index.PutSong(ctx, db, index.Song{ID: "cdg", Path: filepath.Join(dir, "Karaoke.mp3"), Title: "Karaoke", Artist: "Toto", Manifest: []byte(cdgManifest)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Karaoke.cdg"), []byte("graphics"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "rosanna", Path: filepath.Join(dir, "Rosanna.mp3"), Title: "Rosanna", Artist: "Toto", Manifest: []byte(`{"title":"Rosanna","artist":"Toto","durationMs":330000}`)}); err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "tagged", Path: filepath.Join(dir, "Tagged.mp3"), Title: "Tagged", Artist: "Toto", Manifest: []byte(`{"title":"Tagged","artist":"Toto","durationMs":1000}`), Lyrics: "words from the tags"}); err != nil {
		t.Fatal(err)
	}
	lrclibCalls := 0
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lrclibCalls++
		if r.URL.Query().Get("q") == "Toto - Hold the Line" || r.URL.Query().Get("track_name") == "Rosanna" {
			_, _ = w.Write([]byte(`[{"duration":330,"syncedLyrics":"[00:02.00]found"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(lrclib.Close)
	lyricsClient := lyrics.NewLRCLIB("test")
	lyricsClient.BaseURL = lrclib.URL
	h := New(Options{Songs: db, Lyrics: lyricsClient})

	t.Run("search", func(t *testing.T) {
		var body struct {
			Songs  []map[string]any `json:"songs"`
			Online []any            `json:"online"`
		}
		rec := get(t, h, "/api/v1/songs/search?q=afr")
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if len(body.Songs) != 1 || body.Songs[0]["title"] != "Africa" || body.Online == nil {
			t.Errorf("search = %s", rec.Body)
		}
		if rec := get(t, h, "/api/v1/songs/search"); !strings.Contains(rec.Body.String(), "Rosanna") {
			t.Errorf("search without q should list the library: %s", rec.Body)
		}
	})

	t.Run("manifest", func(t *testing.T) {
		if rec := get(t, h, "/api/v1/songs/africa"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != manifest {
			t.Errorf("GET song = %d %s", rec.Code, rec.Body)
		}
		if rec := get(t, h, "/api/v1/songs/nope"); rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("GET unknown song = %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
	})

	t.Run("lyrics", func(t *testing.T) {
		for path, want := range map[string]string{
			"/api/v1/songs/africa/lyrics":                                   `"text":"Tin roofs hum"`,      // .lrc beside the file
			"/api/v1/songs/rosanna/lyrics":                                  `"text":"found"`,              // LRCLIB by title and artist
			"/api/v1/lyrics/search?q=Toto+-+Hold+the+Line+(Official+Video)": `"text":"found"`,              // cleaned video title
			"/api/v1/songs/tagged/lyrics":                                   `"timingGranularity":"plain"`, // embedded tag, unsynced
		} {
			if rec := get(t, h, path); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body)
			}
		}
		if rec := get(t, h, "/api/v1/lyrics/search?q=unknown"); rec.Code != http.StatusNotFound {
			t.Errorf("lyrics nobody has = %d", rec.Code)
		}
		// Answers, and misses, are kept in the index: asking again does not reach LRCLIB.
		calls := lrclibCalls
		for _, path := range []string{"/api/v1/songs/rosanna/lyrics", "/api/v1/lyrics/search?q=unknown"} {
			get(t, h, path)
		}
		if lrclibCalls != calls {
			t.Errorf("LRCLIB asked again for cached lyrics: %d calls, want %d", lrclibCalls, calls)
		}
	})

	t.Run("pitch", func(t *testing.T) {
		if rec := get(t, h, "/api/v1/songs/star/pitch"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"midiNote":64`) {
			t.Errorf("UltraStar pitch = %d %s", rec.Code, rec.Body)
		}
		if rec := get(t, h, "/api/v1/songs/africa/pitch"); rec.Code != http.StatusNotFound {
			t.Errorf("pitch of an .lrc song = %d, want 404", rec.Code)
		}
	})

	t.Run("offset", func(t *testing.T) {
		patch := func(id, body string) *httptest.ResponseRecorder {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/v1/songs/"+id+"/offset", strings.NewReader(body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		if rec := patch("africa", `{"lyricOffsetMs":-150}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"lyricOffsetMs":-150`) {
			t.Errorf("PATCH offset = %d %s", rec.Code, rec.Body)
		}
		if rec := get(t, h, "/api/v1/songs/africa"); !strings.Contains(rec.Body.String(), `"lyricOffsetMs":-150`) {
			t.Errorf("offset not saved: %s", rec.Body)
		}
		for body, want := range map[string]int{
			`{"lyricOffsetMs":1.5}`:     http.StatusBadRequest,
			`{}`:                        http.StatusBadRequest,
			`{"lyricOffsetMs":1,"x":1}`: http.StatusBadRequest,
			`{"lyricOffsetMs":61000}`:   http.StatusBadRequest,
		} {
			if rec := patch("africa", body); rec.Code != want {
				t.Errorf("PATCH %s = %d, want %d", body, rec.Code, want)
			}
		}
		if rec := patch("nope", `{"lyricOffsetMs":0}`); rec.Code != http.StatusNotFound {
			t.Errorf("PATCH unknown song = %d", rec.Code)
		}
	})

	t.Run("stream", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/songs/africa/stream/base", nil)
		req.Header.Set("Range", "bytes=2-4")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" || rec.Header().Get("Content-Type") != "audio/mpeg" {
			t.Errorf("range = %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
		}
		for _, asset := range []string{"lead", "video"} {
			if rec := get(t, h, "/api/v1/songs/africa/stream/"+asset); rec.Code != http.StatusNotFound {
				t.Errorf("missing %s = %d", asset, rec.Code)
			}
		}
		if rec := get(t, h, "/api/v1/songs/cdg/stream/video"); rec.Body.String() != "graphics" || rec.Header().Get("Content-Type") != "application/x-cdg" {
			t.Errorf("CD+G graphics = %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
		}
	})

	t.Run("online without yt-dlp", func(t *testing.T) {
		for _, path := range []string{"/api/v1/songs/search?q=x&scope=online", "/api/v1/live/proxy/FTQbiNvZqaY"} {
			if rec := get(t, h, path); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("GET %s = %d, want 503", path, rec.Code)
			}
		}
	})
}

func TestSongsWithoutLibrary(t *testing.T) {
	h := New(Options{})
	if rec := get(t, h, "/api/v1/songs/search?q=x"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"songs":[]`) {
		t.Errorf("search = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, h, "/api/v1/songs/x/stream/base"); rec.Code != http.StatusNotFound {
		t.Errorf("stream = %d", rec.Code)
	}
}
