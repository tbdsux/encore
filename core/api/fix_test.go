package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// send serves one request with a body ("" for none) and headers ("Name: value").
func send(t *testing.T, h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	for _, hd := range headers {
		name, value, _ := strings.Cut(hd, ": ")
		req.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// readManifest reads a bundle's manifest.json as written.
func readManifest(t *testing.T, bundle string) library.Manifest {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(bundle, "manifest.json")) //nolint:gosec // a test bundle
	if err != nil {
		t.Fatal(err)
	}
	var m library.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFixRoutes(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	dir := t.TempDir()
	audio := filepath.Join(t.TempDir(), "upload.m4a")
	if err := os.WriteFile(audio, []byte("m4a audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle, err := library.SaveBundle(ctx, dir, "Quorple - Zib Zab", library.NewSong{
		Title: "Zib Zab", Artist: "Quorple", DurationMs: 200000, Source: sources.WatchURL("AAAAAAAAAAA"), Audio: audio,
		Lyrics: lyrics.ParseLRC("[00:01.00]zib zab\n[00:05.00]quorple", 200000), LyricsSource: library.LyricsSource{Provider: "lrclib", ID: "4242"},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := library.IndexBundle(ctx, db, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "loose", Path: filepath.Join(dir, "Loose.mp3"), Manifest: []byte(`{"title":"Loose","artist":"Quorple","durationMs":1000}`)}); err != nil {
		t.Fatal(err)
	}
	var beforeRecord func() // runs as LRCLIB looks a record up, e.g. a job ending meanwhile
	lrclib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if beforeRecord != nil && strings.HasPrefix(r.URL.Path, "/api/get/") {
			beforeRecord()
		}
		const words = `,"hasWordSync":true,"lyricsfile":"lines:\n- text: zib zab\n  start_ms: 1100\n  end_ms: 2600\n  words:\n  - text: zib\n    start_ms: 1100\n  - text: zab\n    start_ms: 1700\n"`
		records := map[string]string{
			"4242": `{"id":4242,"trackName":"Zib Zab","artistName":"Quorple","albumName":"Disc","duration":200,"syncedLyrics":"[00:01.00]zib zab\n[00:05.00]quorple"}`,
			"4243": `{"id":4243,"trackName":"Zib Zab","artistName":"Quorple","albumName":"Deluxe","duration":201.5,"syncedLyrics":"[00:01.10]zib zab\n[00:05.10]quorple"` + words + `}`,
			"4244": `{"id":4244,"trackName":"Zib Zab","artistName":"Quorple","albumName":"Live","duration":230,"syncedLyrics":"[00:09.00]zib zab"}`,
		}
		switch {
		case r.URL.Path == "/api/search":
			_, _ = w.Write([]byte("[" + records["4242"] + "," + records["4243"] + "," + records["4244"] + "]"))
		case records[strings.TrimPrefix(r.URL.Path, "/api/get/")] != "":
			_, _ = w.Write([]byte(records[strings.TrimPrefix(r.URL.Path, "/api/get/")]))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(lrclib.Close)
	lyricsClient := &lyrics.LRCLIB{BaseURL: lrclib.URL, Client: lrclib.Client()}
	down := &lyrics.LRCLIB{BaseURL: "http://127.0.0.1:1", Client: http.DefaultClient}
	h := New(Options{Songs: db, Lyrics: lyricsClient, AI: ai.NewRunner(db, nil)})
	noWorker := New(Options{Songs: db, Lyrics: lyricsClient})
	songPath := "/api/v1/songs/" + id

	t.Run("review", func(t *testing.T) {
		if rec := send(t, h, http.MethodPost, songPath+"/review", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("POST review = %d %s", rec.Code, rec.Body)
		}
		if m := readManifest(t, bundle); !m.Reviewed {
			t.Errorf("bundle manifest = %+v, want reviewed", m)
		}
		if rec := get(t, h, songPath); !strings.Contains(rec.Body.String(), `"reviewed":true`) {
			t.Errorf("GET song = %s, want reviewed", rec.Body)
		}
		for path, want := range map[string]int{"/api/v1/songs/nope/review": http.StatusNotFound, "/api/v1/songs/loose/review": http.StatusConflict} {
			if rec := send(t, h, http.MethodPost, path, ""); rec.Code != want {
				t.Errorf("POST %s = %d, want %d", path, rec.Code, want)
			}
		}
	})

	t.Run("lyrics candidates", func(t *testing.T) {
		var body struct {
			Results []lyricsCandidate `json:"results"`
		}
		rec := get(t, h, songPath+"/lyrics/candidates")
		want := []lyricsCandidate{ // the 230 s record is another recording
			{LrclibID: "4243", Album: "Deluxe", DurationMs: 201500, Lines: 2, HasWordSync: true},
			{LrclibID: "4242", Album: "Disc", DurationMs: 200000, Lines: 2, Current: true},
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Results) != 2 || body.Results[0] != want[0] || body.Results[1] != want[1] {
			t.Errorf("GET candidates = %d %s, want %+v", rec.Code, rec.Body, want)
		}
		if rec := get(t, h, "/api/v1/songs/nope/lyrics/candidates"); rec.Code != http.StatusNotFound {
			t.Errorf("GET candidates of an unknown song = %d", rec.Code)
		}
		if rec := get(t, New(Options{Songs: db, Lyrics: down}), songPath+"/lyrics/candidates"); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("GET candidates with LRCLIB down = %d, want 503", rec.Code)
		}
	})

	t.Run("replace lyrics", func(t *testing.T) {
		for body, want := range map[string]int{
			`{}`:                                  http.StatusBadRequest,
			`not json`:                            http.StatusBadRequest,
			`{"lrclibId":"42a"}`:                  http.StatusBadRequest,
			`{"lrclibId":4243}`:                   http.StatusBadRequest,
			`{"lrc":""}`:                          http.StatusBadRequest,
			`{"lrclibId":"4243","lrc":"[00:01]"}`: http.StatusBadRequest,
			`{"lrc":"just words, no stamps"}`:     http.StatusBadRequest,
			`{"lrclibId":"9"}`:                    http.StatusNotFound, // LRCLIB has no such record
		} {
			if rec := send(t, h, http.MethodPut, songPath+"/lyrics", body); rec.Code != want {
				t.Errorf("PUT %s = %d %s, want %d", body, rec.Code, rec.Body, want)
			}
		}
		for path, want := range map[string]int{"/api/v1/songs/nope/lyrics": http.StatusNotFound, "/api/v1/songs/loose/lyrics": http.StatusConflict} {
			if rec := send(t, h, http.MethodPut, path, `{"lrclibId":"4243"}`); rec.Code != want {
				t.Errorf("PUT %s = %d, want %d", path, rec.Code, want)
			}
		}
		if rec := send(t, noWorker, http.MethodPut, songPath+"/lyrics", `{"lrclibId":"4243"}`); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("PUT without the AI worker = %d, want 503", rec.Code)
		}

		// Another record: its LRC becomes the line-timed source, not its word document (one line here).
		var job Job
		if rec := send(t, h, http.MethodPut, songPath+"/lyrics", `{"lrclibId":"4243"}`); rec.Code != http.StatusAccepted ||
			json.Unmarshal(rec.Body.Bytes(), &job) != nil || job.Type != index.JobUpgrade || job.Status != index.JobQueued || job.SongID != id {
			t.Fatalf("PUT a record = %d %s, want 202 with a queued ai_upgrade", rec.Code, rec.Body)
		}
		source, err := os.ReadFile(filepath.Join(bundle, library.LineLyrics)) //nolint:gosec // a test bundle
		if err != nil {
			t.Fatal(err)
		}
		played, _ := os.ReadFile(filepath.Join(bundle, "lyrics.json")) //nolint:gosec // a test bundle
		var doc lyrics.Lyrics
		if string(played) != string(source) || json.Unmarshal(source, &doc) != nil || doc.TimingGranularity != "line" || len(doc.Lines) != 2 ||
			*doc.Lines[0].StartMs != 1100 || *doc.Lines[1].StartMs != 5100 || doc.Lines[0].Tokens != nil {
			t.Errorf("lyrics = %s and %s, want the record's LRC lines, line-timed, in both", source, played)
		}
		sum := sha256.Sum256(source)
		m := readManifest(t, bundle)
		if m.Source.Lyrics == nil || m.Source.Lyrics.ID != "4243" || m.Reviewed || m.Capabilities.HasWordSync ||
			m.Assets["lyrics"].SHA256 != hex.EncodeToString(sum[:]) || m.Assets["baseAudio"].Path == "" {
			t.Errorf("manifest = %+v, want the record named, reviewed cleared and the lyrics asset updated", m)
		}

		// A job that merges its stems while LRCLIB answers keeps them: only the lyrics fields change.
		beforeRecord = func() {
			_ = library.EditManifest(bundle, func(m map[string]json.RawMessage) error {
				m["assets"] = json.RawMessage(strings.Replace(string(m["assets"]), "{", `{"instrumental":{"path":"stems/instrumental.opus","mimeType":"audio/ogg","sizeBytes":1,"sha256":"x"},`, 1))
				m["capabilities"] = json.RawMessage(`{"hasThreeStems":true,"hasTwoStems":false,"hasWordSync":false,"hasPitchMap":false,"hasVideo":false,"videoHasBurnedLyrics":false}`)
				return nil
			})
		}
		rec := send(t, h, http.MethodPut, songPath+"/lyrics", `{"lrclibId":"4242"}`)
		beforeRecord = nil
		if m := readManifest(t, bundle); rec.Code != http.StatusAccepted || m.Assets["instrumental"].Path == "" || !m.Capabilities.HasThreeStems ||
			m.Source.Lyrics == nil || m.Source.Lyrics.ID != "4242" {
			t.Errorf("PUT while a job merged = %d, manifest %+v; want its stems kept and the record named", rec.Code, m)
		}

		// The user's own .lrc names no record.
		if rec := send(t, h, http.MethodPut, songPath+"/lyrics", `{"lrc":"[00:02.00]blue kites\n[00:04.00]at noon"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("PUT an .lrc = %d %s", rec.Code, rec.Body)
		}
		if m := readManifest(t, bundle); m.Source.Lyrics != nil || m.Source.Reference != sources.WatchURL("AAAAAAAAAAA") {
			t.Errorf("source = %+v, want no lyrics record", m.Source)
		}
		if rec := get(t, h, songPath+"/lyrics"); !strings.Contains(rec.Body.String(), `"text":"blue kites"`) || !strings.Contains(rec.Body.String(), `"timingGranularity":"line"`) {
			t.Errorf("GET lyrics = %s, want the .lrc", rec.Body)
		}
	})

	t.Run("resync", func(t *testing.T) {
		for body, want := range map[string]int{
			`{"lyricOffsetMs":1.5}`:   http.StatusBadRequest,
			`{}`:                      http.StatusBadRequest,
			`{"lyricOffsetMs":61000}`: http.StatusBadRequest,
			`{"x":1}`:                 http.StatusBadRequest,
		} {
			if rec := send(t, h, http.MethodPost, songPath+"/resync", body); rec.Code != want {
				t.Errorf("POST resync %s = %d, want %d", body, rec.Code, want)
			}
		}
		for path, want := range map[string]int{"/api/v1/songs/nope/resync": http.StatusNotFound, "/api/v1/songs/loose/resync": http.StatusConflict} {
			if rec := send(t, h, http.MethodPost, path, ""); rec.Code != want {
				t.Errorf("POST %s = %d, want %d", path, rec.Code, want)
			}
		}
		if rec := send(t, noWorker, http.MethodPost, songPath+"/resync", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("POST resync without the AI worker = %d, want 503", rec.Code)
		}
		// LRCLIB's own word timing, saved without a line source: its line stamps become one.
		const word = `{"formatVersion":1,"timingGranularity":"word","lines":[{"id":"l1","startMs":2000,"endMs":3500,"singer":"A","lane":0,` +
			`"text":"blue kites","timing":"word","tokens":[{"text":"blue ","startMs":2000,"endMs":2600},{"text":"kites","startMs":2600,"endMs":3500}]}]}`
		if err := errors.Join(os.Remove(filepath.Join(bundle, library.LineLyrics)), os.WriteFile(filepath.Join(bundle, "lyrics.json"), []byte(word), 0o600)); err != nil {
			t.Fatal(err)
		}
		if _, err := library.IndexBundle(t.Context(), db, bundle); err != nil {
			t.Fatal(err)
		}
		var job Job
		if rec := send(t, h, http.MethodPost, songPath+"/resync", ""); rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &job) != nil ||
			job.Type != index.JobUpgrade || job.SongID != id {
			t.Errorf("POST resync = %d %s, want 202 with its ai_upgrade", rec.Code, rec.Body)
		}
		if b, err := os.ReadFile(filepath.Join(bundle, library.LineLyrics)); err != nil || //nolint:gosec // a test bundle
			string(b) != `{"formatVersion":1,"timingGranularity":"line","lines":[{"id":"l1","startMs":2000,"endMs":3500,"singer":"A","lane":0,"text":"blue kites"}]}` {
			t.Errorf("line source = %s, %v; want the word document's lines, line-timed", b, err)
		}
		if rec := send(t, h, http.MethodPost, songPath+"/resync", `{"lyricOffsetMs":-1500}`); rec.Code != http.StatusAccepted {
			t.Errorf("POST resync with a nudge = %d %s", rec.Code, rec.Body)
		}
		if m := readManifest(t, bundle); m.LyricOffsetMs != -1500 {
			t.Errorf("bundle nudge = %d, want -1500", m.LyricOffsetMs)
		}
		// A nudge saved on its own reaches the bundle too, so it outlives the index.
		if rec := send(t, h, http.MethodPatch, songPath+"/offset", `{"lyricOffsetMs":250}`); rec.Code != http.StatusOK || readManifest(t, bundle).LyricOffsetMs != 250 {
			t.Errorf("PATCH offset = %d %s, want it in the bundle", rec.Code, rec.Body)
		}

		// While its job runs, the worker has read what it aligns: a change now would be undone.
		if running, ok, err := index.NextJob(t.Context(), db, index.JobUpgrade); !ok || err != nil || running.SongID != id {
			t.Fatalf("NextJob = %+v, %v, %v", running, ok, err)
		}
		source, _ := os.ReadFile(filepath.Join(bundle, library.LineLyrics)) //nolint:gosec // a test bundle
		for method, body := range map[string]string{http.MethodPost: `{"lyricOffsetMs":-300}`, http.MethodPut: `{"lrc":"[00:03.00]red sails"}`} {
			path := map[string]string{http.MethodPost: "/resync", http.MethodPut: "/lyrics"}[method]
			if rec := send(t, h, method, songPath+path, body); rec.Code != http.StatusConflict {
				t.Errorf("%s %s while its job runs = %d %s, want 409", method, path, rec.Code, rec.Body)
			}
		}
		if after, _ := os.ReadFile(filepath.Join(bundle, library.LineLyrics)); string(after) != string(source) || readManifest(t, bundle).LyricOffsetMs != 250 { //nolint:gosec // a test bundle
			t.Errorf("a refused change changed the song: %s, nudge %d", after, readManifest(t, bundle).LyricOffsetMs)
		}
	})

	t.Run("delete", func(t *testing.T) {
		ctx := t.Context()
		c := catalog.New(db, nil, nil, nil, nil)
		if err := c.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE catalog SET song_id = ? WHERE id = 'queen-bohemian-rhapsody'`, id); err != nil {
			t.Fatal(err)
		}
		upgrade, ok, err := index.ActiveJob(ctx, db, index.JobUpgrade, id, "")
		if err != nil || !ok {
			t.Fatalf("no upgrade to cancel: %v", err)
		}
		// An upload picked to replace it, still to fetch: its download would bring the song back.
		if _, err := db.ExecContext(ctx, `UPDATE catalog SET entry = json_set(entry, '$.videoId', 'CCCCCCCCCCC') WHERE id = 'queen-bohemian-rhapsody'`); err != nil {
			t.Fatal(err)
		}
		repick, err := index.AddJob(ctx, db, index.Job{Type: index.JobDownload, CatalogID: "queen-bohemian-rhapsody", Priority: 1})
		if err != nil {
			t.Fatal(err)
		}
		h := New(Options{Songs: db, Lyrics: lyricsClient, AI: ai.NewRunner(db, nil), Catalog: c})
		for path, want := range map[string]int{"/api/v1/songs/nope": http.StatusNotFound, "/api/v1/songs/loose": http.StatusConflict} {
			if rec := send(t, h, http.MethodDelete, path, ""); rec.Code != want {
				t.Errorf("DELETE %s = %d, want %d", path, rec.Code, want)
			}
		}
		if rec := send(t, h, http.MethodDelete, songPath, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
		}
		if _, err := os.Stat(bundle); !os.IsNotExist(err) {
			t.Errorf("bundle still in the music folder: %v", err)
		}
		if trashed, _ := os.ReadDir(filepath.Join(dir, ".encore-trash")); len(trashed) != 1 {
			t.Errorf("trash holds %v, want the bundle", trashed)
		}
		if rec := get(t, h, songPath); rec.Code != http.StatusNotFound {
			t.Errorf("GET a removed song = %d, want 404", rec.Code)
		}
		if statuses := jobStatuses(t, db); statuses[upgrade.ID] != index.JobCancelled || statuses[repick.ID] != index.JobCancelled {
			t.Errorf("its upgrade = %s, the re-pick = %s; want both cancelled", statuses[upgrade.ID], statuses[repick.ID])
		}
		if found, err := c.Search(ctx, catalog.Query{Q: "bohemian"}); err != nil || len(found) != 1 || found[0].SongID != "" || found[0].Status != catalog.StatusNew {
			t.Errorf("catalog entry = %+v, %v; want unlinked, to Get again", found, err)
		}
		// Search hides a link to a song gone from the index: the column itself is cleared, and the pick dropped.
		var linked, pick string
		if err := db.QueryRowContext(ctx, `SELECT song_id, COALESCE(json_extract(entry, '$.videoId'), '') FROM catalog WHERE id = 'queen-bohemian-rhapsody'`).Scan(&linked, &pick); err != nil ||
			linked != "" || pick != "" {
			t.Errorf("catalog row: song_id %q, videoId %q, %v; want both cleared", linked, pick, err)
		}
		if rec := send(t, h, http.MethodDelete, songPath, ""); rec.Code != http.StatusNotFound {
			t.Errorf("DELETE again = %d, want 404", rec.Code)
		}
	})
}
