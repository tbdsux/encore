package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

func TestBundleStream(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(dir, "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	bundle := filepath.Join(dir, "Song.ksong")
	manifest := `{"schemaVersion":1,"id":"01JF8Z5Q4N2V7XK3M9T6R8W0YC","title":"Song","artist":"Band","durationMs":1000,
		"assets":{"baseAudio":{"path":"audio.opus","mimeType":"audio/ogg","sizeBytes":10,"sha256":"x"},
		          "lead":{"path":"../outside.opus","mimeType":"audio/ogg","sizeBytes":1,"sha256":"x"}}}`
	for name, body := range map[string]string{"manifest.json": manifest, "audio.opus": "0123456789"} {
		if err := os.MkdirAll(bundle, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "outside.opus"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := library.IndexBundle(ctx, db, bundle); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db})
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/songs/01JF8Z5Q4N2V7XK3M9T6R8W0YC/stream/base", nil)
	req.Header.Set("Range", "bytes=2-4")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" || rec.Header().Get("Content-Type") != "audio/ogg" {
		t.Errorf("bundle range = %d %q %q", rec.Code, rec.Body, rec.Header().Get("Content-Type"))
	}
	for _, asset := range []string{"lead", "video", "cover"} {
		if rec := get(t, h, "/api/v1/songs/01JF8Z5Q4N2V7XK3M9T6R8W0YC/stream/"+asset); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("stream %s = %d %s, want 404", asset, rec.Code, rec.Body)
		}
	}
}

func TestDownloadsChecksTheRequest(t *testing.T) {
	db, err := index.Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	post := func(h http.Handler, body string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/downloads", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	withLibrary := New(Options{Songs: db, Library: t.TempDir})
	for body, want := range map[string]int{
		`{"url":"https://www.youtube.com/watch?v=FTQbiNvZqaY"}`: http.StatusServiceUnavailable, // no yt-dlp
		`{"url":"https://example.com/song.mp3"}`:                http.StatusBadRequest,
		`{"url":"https://youtu.be/x","extra":1}`:                http.StatusBadRequest,
		`not json`:                                              http.StatusBadRequest,
	} {
		if got := post(withLibrary, body); got != want {
			t.Errorf("POST %s = %d, want %d", body, got, want)
		}
	}
	fakeYtDlp(t)
	rec := httptest.NewRecorder()
	New(Options{Songs: db, Online: &sources.YtDlp{}}).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/downloads", strings.NewReader(`{"url":"https://youtu.be/FTQbiNvZqaY"}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "music folder") {
		t.Errorf("POST without a music folder = %d %s, want 503", rec.Code, rec.Body)
	}
}

func TestSaveOfflineQueuesAnUpgrade(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fakeYtDlp(t)
	lib := t.TempDir()
	h := New(Options{Songs: db, Online: sources.NewYtDlp(t.TempDir()), Library: func() string { return lib }, AI: ai.NewRunner(db, []string{"ai-separator"})})
	// save posts body and returns the song and its queued ai_upgrade jobs.
	save := func(body string) (string, int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/downloads", strings.NewReader(body)))
		var saved Job
		if err := json.Unmarshal(rec.Body.Bytes(), &saved); rec.Code != http.StatusAccepted && rec.Code != http.StatusOK || err != nil || saved.SongID == "" {
			t.Fatalf("POST %s = %d %s", body, rec.Code, rec.Body)
		}
		jobs, err := index.ListJobs(ctx, db, 100)
		if err != nil {
			t.Fatal(err)
		}
		upgrades := 0
		for _, j := range jobs {
			if j.Type == index.JobUpgrade && j.SongID == saved.SongID && j.Status == index.JobQueued {
				upgrades++
			}
		}
		return saved.SongID, upgrades
	}
	const song, video = `{"url":"https://youtu.be/FTQbiNvZqaY"}`, `{"url":"https://youtu.be/-2Uu0J4aYyE","karaokeVideo":true}`
	songID, upgrades := save(song)
	if upgrades != 1 {
		t.Errorf("POST %s queued %d ai_upgrade jobs, want 1", song, upgrades)
	}
	if _, upgrades := save(video); upgrades != 0 { // a video shows its own lyrics
		t.Errorf("POST %s queued %d ai_upgrade jobs, want 0", video, upgrades)
	}
	if _, upgrades := save(`{"url":"https://youtu.be/-2Uu0J4aYyE"}`); upgrades != 0 { // the video saved before stays
		t.Errorf("saving a karaoke video again without it queued %d ai_upgrade jobs, want 0", upgrades)
	}

	// The upgrade runs and splits the song; saving it again keeps its bundle and queues nothing.
	if job, ok, err := index.NextJob(ctx, db, index.JobUpgrade); err != nil || !ok {
		t.Fatalf("NextJob = %v, %v", ok, err)
	} else if err := index.FinishJob(ctx, db, job.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	s, err := index.GetSong(ctx, db, songID)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(s.Path, "manifest.json")
	b, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var m library.Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m.Capabilities.HasThreeStems = true
	if b, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if again, upgrades := save(song); again != songID || upgrades != 0 {
		t.Errorf("saving a split song again = %s with %d queued ai_upgrade jobs, want %s with none", again, upgrades, songID)
	}
}

// Saving takes the lyrics of the LRCLIB recording as long as the upload and names the record, takes
// LRCLIB's closest lyrics when none is, empties the download cache and saves a track only once.
func TestSaveOfflineLyricsAndDedupe(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	fakeYtDlp(t) // every upload is 12 s long
	var seconds atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `[{"id":4242,"trackName":"Song","artistName":"Band","albumName":"Disc","duration":%d,"instrumental":false,`+
			`"syncedLyrics":"[00:01.00]zib zab\n[00:05.00]quorple"}]`, seconds.Load())
	}))
	t.Cleanup(srv.Close)
	cache, lib := t.TempDir(), t.TempDir()
	h := New(Options{Songs: db, Online: sources.NewYtDlp(cache), Lyrics: &lyrics.LRCLIB{BaseURL: srv.URL, Client: srv.Client()}, Library: func() string { return lib }})
	save := func(url string, wantCode int) Job {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/downloads", strings.NewReader(`{"url":"`+url+`"}`)))
		var job Job
		if err := json.Unmarshal(rec.Body.Bytes(), &job); rec.Code != wantCode || err != nil || job.SongID == "" || job.Status != index.JobDone {
			t.Fatalf("POST %s = %d %s, want %d", url, rec.Code, rec.Body, wantCode)
		}
		return job
	}
	// saved returns a song's lyrics document and the LRCLIB record its manifest names.
	saved := func(songID string) (doc, record string) {
		t.Helper()
		s, err := index.GetSong(ctx, db, songID)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Source struct {
				Lyrics struct{ Provider, ID string }
			}
		}
		if err := json.Unmarshal(s.Manifest, &m); err != nil {
			t.Fatal(err)
		}
		if m.Source.Lyrics.ID != "" && m.Source.Lyrics.Provider != "lrclib" {
			t.Errorf("source.lyrics = %+v, want provider lrclib", m.Source.Lyrics)
		}
		return s.Lyrics, m.Source.Lyrics.ID
	}

	seconds.Store(12)
	first := save("https://youtu.be/FTQbiNvZqaY", http.StatusAccepted)
	if doc, record := saved(first.SongID); !strings.Contains(doc, "quorple") || record != "4242" || first.Existing {
		t.Errorf("saved %q with record %q, existing %v; want the record's lyrics and id", doc, record, first.Existing)
	}
	if left, err := os.ReadDir(cache); err != nil || len(left) != 0 {
		t.Errorf("download cache after saving = %v, %v; want empty", left, err)
	}
	// The track still playing goes on from its bundle, without downloading it again.
	if rec := get(t, h, "/api/v1/live/proxy/FTQbiNvZqaY"); rec.Code != http.StatusOK || rec.Body.String() != "media\n" {
		t.Errorf("GET its stream after saving = %d %q, want the saved audio", rec.Code, rec.Body)
	}
	if left, err := os.ReadDir(cache); err != nil || len(left) != 0 {
		t.Errorf("download cache after streaming the saved track = %v, %v; want empty", left, err)
	}
	if again := save("https://www.youtube.com/watch?v=FTQbiNvZqaY", http.StatusOK); again.SongID != first.SongID || !again.Existing ||
		again.Type != index.JobDownload {
		t.Errorf("saving again = %+v, want the existing song %s", again, first.SongID)
	}
	if bundles, err := os.ReadDir(lib); err != nil || len(bundles) != 1 {
		t.Errorf("music folder = %v, %v; want one bundle", bundles, err)
	}

	seconds.Store(20) // a recording 8 s longer: no record is the upload's, Find's closest lyrics are
	if doc, record := saved(save("https://youtu.be/-2Uu0J4aYyE", http.StatusAccepted).SongID); !strings.Contains(doc, "quorple") || record != "" {
		t.Errorf("fallback saved %q with record %q, want lyrics without a record", doc, record)
	}
}

func TestPickRecord(t *testing.T) {
	words := &lyrics.Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: []lyrics.Line{{ID: "l1", Text: "zib"}}}
	clusters := []lyrics.Cluster{
		{DurationMs: 228000, Votes: 8, Records: []lyrics.Record{{ID: "1", DurationMs: 228000, Synced: "[00:01.00]zab", Words: words}}},
		{DurationMs: 225000, Votes: 7, Records: []lyrics.Record{ // its best record is another edit's
			{ID: "3", DurationMs: 223500, Synced: "[00:01.00]zab", Words: words},
			{ID: "2", DurationMs: 225400, Synced: "[00:01.00]zab", Words: words},
		}},
	}
	for _, tc := range []struct {
		upload    int64
		id        string
		wordTimed bool
		noLyrics  bool
	}{
		{228500, "1", true, false},  // within 1 s of the record: its word timing
		{229500, "1", false, false}, // within 2 s of the cluster, not 1 s of the record: its LRC
		{225000, "2", true, false},  // the first cluster is 3 s off
		{240000, "", false, true},   // no recording this long
	} {
		doc, id := pickRecord(clusters, tc.upload)
		if id != tc.id || (doc == nil) != tc.noLyrics || !tc.noLyrics && (doc == words) != tc.wordTimed {
			t.Errorf("pickRecord(%d) = %v, %q; want record %q, word-timed %v", tc.upload, doc, id, tc.id, tc.wordTimed)
		}
	}
	if doc, id := pickRecord(nil, 1000); doc != nil || id != "" {
		t.Errorf("pickRecord(none) = %v, %q", doc, id)
	}
}

func TestSongName(t *testing.T) {
	for _, tc := range []struct {
		track         sources.Track
		title, artist string
	}{
		{sources.Track{Title: "Toto - Africa (Official HD Video)", Channel: "TotoVEVO"}, "Africa", "Toto"},
		{sources.Track{Title: "Africa", Channel: "Toto - Topic"}, "Africa", "Toto"},
		{sources.Track{Title: "anything", Track: "Africa", Artist: "Toto"}, "Africa", "Toto"},
		{sources.Track{Title: "(Live)"}, "(Live)", "Unknown artist"},
	} {
		if title, artist := songName(tc.track); title != tc.title || artist != tc.artist {
			t.Errorf("songName(%+v) = %q, %q; want %q, %q", tc.track, title, artist, tc.title, tc.artist)
		}
	}
}
