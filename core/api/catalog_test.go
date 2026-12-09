package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

func TestCatalog(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	offline := catalog.New(db, nil, nil, nil, nil)
	if err := offline.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: offline})

	var packs struct {
		Packs []catalog.Pack `json:"packs"`
	}
	if rec := get(t, h, "/api/v1/catalog/packs"); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &packs) != nil ||
		len(packs.Packs) != 6 || packs.Packs[0].ID != "classics" || packs.Packs[0].Count == 0 {
		t.Fatalf("GET /catalog/packs = %d %s", rec.Code, rec.Body)
	}
	var list struct {
		Entries []map[string]any `json:"entries"`
	}
	rec := get(t, h, "/api/v1/catalog?q=bohemian&duet=false")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Entries) != 1 ||
		list.Entries[0]["id"] != "queen-bohemian-rhapsody" || list.Entries[0]["status"] != "new" || list.Entries[0]["decade"] != "1970s" {
		t.Errorf("GET /catalog?q=bohemian = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, h, "/api/v1/catalog?pack=duets&duet=true&status=new&limit=500"); rec.Code != http.StatusOK ||
		json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Entries) != packs.Packs[1].Count {
		t.Errorf("GET duets = %d, %d entries; want %d", rec.Code, len(list.Entries), packs.Packs[1].Count)
	}
	for _, query := range []string{"limit=0", "limit=501", "limit=ten", "duet=maybe", "status=lost"} {
		if rec := get(t, h, "/api/v1/catalog?"+query); rec.Code != http.StatusBadRequest {
			t.Errorf("GET /catalog?%s = %d, want 400", query, rec.Code)
		}
	}

	post := func(h http.Handler, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil))
		return rec
	}
	for path, want := range map[string]int{
		"/api/v1/catalog/no-such-song/fetch":            http.StatusNotFound,
		"/api/v1/catalog/packs/no-such-pack/fetch":      http.StatusNotFound,
		"/api/v1/catalog/queen-bohemian-rhapsody/fetch": http.StatusServiceUnavailable, // no yt-dlp
		"/api/v1/catalog/packs/duets/fetch":             http.StatusServiceUnavailable,
	} {
		if rec := post(h, path); rec.Code != want {
			t.Errorf("POST %s = %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
	fakeYtDlp(t) // yt-dlp must be on PATH to queue fetches
	noFolder := catalog.New(db, &sources.YtDlp{}, lyrics.NewLRCLIB("test"), func() string { return "" }, nil)
	if rec := post(New(Options{Songs: db, Catalog: noFolder}), "/api/v1/catalog/queen-bohemian-rhapsody/fetch"); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "music folder") {
		t.Errorf("POST without a music folder = %d %s, want 503", rec.Code, rec.Body)
	}

	// yt-dlp itself is only run by catalog.Run, which this test does not start.
	h = New(Options{Songs: db, Catalog: catalog.New(db, &sources.YtDlp{}, lyrics.NewLRCLIB("test"), t.TempDir, nil)})
	var job Job
	if rec := post(h, "/api/v1/catalog/queen-bohemian-rhapsody/fetch"); rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &job) != nil ||
		job.Type != index.JobDownload || job.Status != index.JobQueued || job.CatalogID != "queen-bohemian-rhapsody" {
		t.Fatalf("POST fetch = %d %s", rec.Code, rec.Body)
	}
	var again Job
	if rec := post(h, "/api/v1/catalog/queen-bohemian-rhapsody/fetch"); json.Unmarshal(rec.Body.Bytes(), &again) != nil || again.ID != job.ID {
		t.Errorf("POST fetch again = %s, want job %s", rec.Body, job.ID)
	}
	var jobs struct {
		Jobs []Job `json:"jobs"`
	}
	if rec := post(h, "/api/v1/catalog/packs/duets/fetch"); rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &jobs) != nil ||
		len(jobs.Jobs) != packs.Packs[1].Count {
		t.Errorf("POST duets fetch = %d, %d jobs; want %d", rec.Code, len(jobs.Jobs), packs.Packs[1].Count)
	}
	if rec := post(h, "/api/v1/catalog/packs/duets/fetch"); rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"jobs":[]}` {
		t.Errorf("POST duets fetch again = %d %s, want no new jobs", rec.Code, rec.Body)
	}
	// The single fetch runs before the pack queued after it.
	if rec := get(t, h, "/api/v1/catalog?q=bohemian"); !strings.Contains(rec.Body.String(), `"status":"queued"`) ||
		!strings.Contains(rec.Body.String(), `"job":{"status":"queued","ahead":0}`) {
		t.Errorf("queued entry = %s", rec.Body)
	}
}

func TestCatalogWithoutOne(t *testing.T) {
	h := New(Options{})
	for path, want := range map[string]string{
		"/api/v1/catalog/packs": `{"packs":[]}`,
		"/api/v1/catalog":       `{"entries":[]}`,
	} {
		if rec := get(t, h, path); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("GET %s = %d %s, want %s", path, rec.Code, rec.Body, want)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/catalog/queen-bohemian-rhapsody/fetch", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST fetch without a catalog = %d, want 404", rec.Code)
	}
}

// fakeLRCLIB serves one invented record, id 4242, to every search and to GET /api/get/4242, and
// answers 404 for any other record.
func fakeLRCLIB(t *testing.T) *lyrics.LRCLIB {
	t.Helper()
	const record = `{"id":4242,"trackName":"Zib Zab","artistName":"Quorple","albumName":"Disc","duration":200,"instrumental":false,` +
		`"syncedLyrics":"[00:01.00]zib zab\n[00:05.00]quorple"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			_, _ = w.Write([]byte("[" + record + "]"))
		case "/api/get/4242":
			_, _ = w.Write([]byte(record))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &lyrics.LRCLIB{BaseURL: srv.URL, Client: srv.Client()}
}

func TestCatalogMore(t *testing.T) {
	db := testDB(t)
	c := catalog.New(db, nil, fakeLRCLIB(t), nil, nil)
	if err := c.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: c})
	for _, query := range []string{"", "q=", "q=%20", "q=zib&limit=0", "q=zib&limit=51", "q=zib&limit=ten"} {
		if rec := get(t, h, "/api/v1/catalog/more?"+query); rec.Code != http.StatusBadRequest {
			t.Errorf("GET /catalog/more?%s = %d, want 400", query, rec.Code)
		}
	}
	var body struct {
		Results []catalog.More `json:"results"`
	}
	if rec := get(t, h, "/api/v1/catalog/more?q=zib&limit=5"); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil ||
		len(body.Results) != 1 || body.Results[0].LrclibID != "4242" || body.Results[0].Title != "Zib Zab" || body.Results[0].DurationMs != 200000 {
		t.Errorf("GET /catalog/more = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, New(Options{}), "/api/v1/catalog/more?q=zib"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"results":[]}` {
		t.Errorf("GET /catalog/more without a catalog = %d %s", rec.Code, rec.Body)
	}
	down := &lyrics.LRCLIB{BaseURL: "http://127.0.0.1:1", Client: http.DefaultClient}
	if rec := get(t, New(Options{Songs: db, Catalog: catalog.New(db, nil, down, nil, nil)}), "/api/v1/catalog/more?q=zib"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET /catalog/more with LRCLIB down = %d %s, want 503", rec.Code, rec.Body)
	}
}

func TestCatalogEntries(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	lrclib := fakeLRCLIB(t)
	post := func(h http.Handler, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/catalog/entries", strings.NewReader(body)))
		return rec
	}
	for body, want := range map[string]int{
		`{}`:                        http.StatusBadRequest,
		`{"lrclibId":""}`:           http.StatusBadRequest,
		`{"lrclibId":"42a"}`:        http.StatusBadRequest,
		`{"lrclibId":4242}`:         http.StatusBadRequest,
		`{"lrclibId":"4242","x":1}`: http.StatusBadRequest,
		`not json`:                  http.StatusBadRequest,
		`{"lrclibId":"4242"}`:       http.StatusNotFound, // no catalog
	} {
		if rec := post(New(Options{}), body); rec.Code != want {
			t.Errorf("POST %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	offlineDB := testDB(t)
	offline := catalog.New(offlineDB, nil, lrclib, t.TempDir, nil) // no yt-dlp: fetching is off
	if rec := post(New(Options{Songs: offlineDB, Catalog: offline}), `{"lrclibId":"4242"}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("POST without yt-dlp = %d %s, want 503", rec.Code, rec.Body)
	}

	fakeYtDlp(t) // catalog.Run, which would run it, is not started
	c := catalog.New(db, sources.NewYtDlp(t.TempDir()), lrclib, t.TempDir, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: c})
	if rec := post(h, `{"lrclibId":"999"}`); rec.Code != http.StatusNotFound {
		t.Errorf("POST an unknown record = %d %s, want 404", rec.Code, rec.Body)
	}
	down := catalog.New(db, &sources.YtDlp{}, &lyrics.LRCLIB{BaseURL: "http://127.0.0.1:1", Client: http.DefaultClient}, t.TempDir, nil)
	if rec := post(New(Options{Songs: db, Catalog: down}), `{"lrclibId":"4242"}`); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), "LRCLIB") {
		t.Errorf("POST with LRCLIB down = %d %s, want 503 naming LRCLIB", rec.Code, rec.Body)
	}
	var entry catalog.Entry
	rec := post(h, `{"lrclibId":"4242"}`)
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &entry) != nil || entry.ID == "" ||
		!strings.Contains(rec.Body.String(), `"user":true`) || entry.Status != "queued" {
		t.Fatalf("POST a record = %d %s, want 201 with a queued user entry", rec.Code, rec.Body)
	}
	var again catalog.Entry
	if rec := post(h, `{"lrclibId":"4242"}`); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &again) != nil || again.ID != entry.ID {
		t.Errorf("POST it again = %d %s, want 200 with entry %s", rec.Code, rec.Body, entry.ID)
	}

	// Re-picking its upload: the ranked uploads other than its song's, and a fetch of the one picked.
	saved := `{"source":{"type":"external_adapter","reference":"` + sources.WatchURL("AAAAAAAAAAA") + `"}}`
	if err := index.PutSong(ctx, db, index.Song{ID: "s-zib", Path: "/music/zib.ksong", Manifest: []byte(saved)}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE catalog SET song_id = 's-zib' WHERE id = ?`, entry.ID); err != nil {
		t.Fatal(err)
	}
	var candidates struct {
		Results []sources.Candidate `json:"results"`
	}
	if rec := get(t, h, "/api/v1/catalog/"+entry.ID+"/candidates"); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &candidates) != nil ||
		len(candidates.Results) != 1 || candidates.Results[0].ID != "BBBBBBBBBBB" {
		t.Errorf("GET candidates = %d %s, want the official video only", rec.Code, rec.Body)
	}
	for path, want := range map[string]int{
		"/api/v1/catalog/no-such-song/candidates":     http.StatusNotFound,
		"/api/v1/catalog/" + entry.ID + "/candidates": http.StatusServiceUnavailable, // LRCLIB down
	} {
		if rec := get(t, New(Options{Songs: db, Catalog: down}), path); rec.Code != want {
			t.Errorf("GET %s = %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
	if rec := get(t, New(Options{Songs: db, Catalog: offline}), "/api/v1/catalog/"+entry.ID+"/candidates"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET candidates without yt-dlp = %d, want 503", rec.Code)
	}
	if rec := get(t, New(Options{}), "/api/v1/catalog/"+entry.ID+"/candidates"); rec.Code != http.StatusNotFound {
		t.Errorf("GET candidates without a catalog = %d, want 404", rec.Code)
	}
	fetch := func(id, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/catalog/"+id+"/fetch", strings.NewReader(body)))
		return rec
	}
	for body, want := range map[string]int{
		`{"videoId":"short"}`:             http.StatusBadRequest,
		`{"videoId":"BBBBBBBBBBB","x":1}`: http.StatusBadRequest,
		`not json`:                        http.StatusBadRequest,
		`{"videoId":"BBBBBBBBBBB"}`:       http.StatusAccepted,
		`{}`:                              http.StatusAccepted, // no pick: the entry's song, as without a body
	} {
		if rec := fetch(entry.ID, body); rec.Code != want {
			t.Errorf("POST fetch %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := fetch("no-such-song", `{"videoId":"BBBBBBBBBBB"}`); rec.Code != http.StatusNotFound {
		t.Errorf("POST fetch of an unknown entry = %d, want 404", rec.Code)
	}
	if j, ok, err := index.ActiveJob(ctx, db, index.JobDownload, "", entry.ID); err != nil || !ok || j.Priority == 0 {
		t.Errorf("picked upload's fetch = %+v, %v, %v; want queued at the front", j, ok, err)
	}
}

func TestUserPacks(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := catalog.New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: c})

	for _, body := range []string{``, `{}`, `{"title": "  "}`, `{"title": "` + strings.Repeat("x", 61) + `"}`, `{"title": "a", "more": 1}`} {
		if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs", body); rec.Code != http.StatusBadRequest {
			t.Errorf("POST /catalog/packs %s = %d, want 400", body, rec.Code)
		}
	}
	var p catalog.Pack
	if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs", `{"title": " Party "}`); rec.Code != http.StatusCreated ||
		json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Title != "Party" || !p.User || p.Count != 0 {
		t.Fatalf("POST /catalog/packs = %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs", `{"title": "party"}`); rec.Code != http.StatusConflict {
		t.Errorf("POST /catalog/packs again = %d, want 409", rec.Code)
	}
	entry := "/api/v1/catalog/packs/" + p.ID + "/entries/queen-bohemian-rhapsody"
	for _, req := range [][2]string{
		{http.MethodPut, "/api/v1/catalog/packs/classics/entries/queen-bohemian-rhapsody"},
		{http.MethodPut, "/api/v1/catalog/packs/" + p.ID + "/entries/nope"},
		{http.MethodDelete, "/api/v1/catalog/packs/nope/entries/queen-bohemian-rhapsody"},
		{http.MethodDelete, "/api/v1/catalog/packs/classics"},
	} {
		if rec := send(t, h, req[0], req[1], ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", req[0], req[1], rec.Code)
		}
	}
	if rec := send(t, h, http.MethodPut, entry, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT %s = %d %s", entry, rec.Code, rec.Body)
	}
	var list struct {
		Entries []catalog.Entry `json:"entries"`
	}
	if rec := get(t, h, "/api/v1/catalog?pack="+p.ID); json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Entries) != 1 {
		t.Errorf("GET the pack = %s, want Bohemian Rhapsody", rec.Body)
	}
	if rec := get(t, h, "/api/v1/catalog/packs"); !strings.Contains(rec.Body.String(), `"title":"Party","description":"A pack you made.","count":1,"user":true`) {
		t.Errorf("GET /catalog/packs = %s, want Party with 1 song", rec.Body)
	}
	if rec := send(t, h, http.MethodDelete, entry, ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE %s = %d", entry, rec.Code)
	}
	if rec := send(t, h, http.MethodDelete, "/api/v1/catalog/packs/"+p.ID, ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE the pack = %d", rec.Code)
	}
	if rec := get(t, h, "/api/v1/catalog/packs"); strings.Contains(rec.Body.String(), "Party") {
		t.Errorf("GET /catalog/packs after DELETE = %s", rec.Body)
	}
}

func TestPackFiles(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := catalog.New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: c})

	file := `{"id": "x", "title": "Party", "description": "Any.", "songs": [
		{"title": "Bohemian Rhapsody", "artist": "Queen", "year": 1975, "genres": ["Rock"], "language": "en", "duet": false},
		{"title": "Paper Moons", "artist": "Invented Band", "genres": [], "duet": false}]}`
	var p catalog.Pack
	if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs/import", file); rec.Code != http.StatusCreated ||
		json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Title != "Party" || p.Count != 2 || !p.User {
		t.Fatalf("POST import = %d %s", rec.Code, rec.Body)
	}
	for body, want := range map[string]int{
		file: http.StatusConflict,
		`{"title": "Bad", "songs": [{"title": "T", "artist": "A", "year": 1850, "genres": [], "duet": false}]}`: http.StatusBadRequest,
		`{"title": "Big", "songs": [], "pad": "` + strings.Repeat("x", 1<<20) + `"}`:                            http.StatusRequestEntityTooLarge,
	} {
		if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs/import", body); rec.Code != want {
			t.Errorf("POST import %.40s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs/import", `{"title": "Bad", "songs": []}`); !strings.Contains(rec.Body.String(), "The pack has no songs.") {
		t.Errorf("POST import of a bad file = %s, want why", rec.Body)
	}

	path := "/api/v1/catalog/packs/" + p.ID
	for body, want := range map[string]int{`{"title": "Friday"}`: http.StatusOK, `{"title": ""}`: http.StatusBadRequest, `{}`: http.StatusBadRequest} {
		if rec := send(t, h, http.MethodPatch, path, body); rec.Code != want {
			t.Errorf("PATCH %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := send(t, h, http.MethodPost, "/api/v1/catalog/packs", `{"title": "Other"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST /catalog/packs = %d", rec.Code)
	}
	for req, want := range map[[2]string]int{
		{path, `{"title": "other"}`}:                         http.StatusConflict,
		{"/api/v1/catalog/packs/classics", `{"title": "A"}`}: http.StatusNotFound,
	} {
		if rec := send(t, h, http.MethodPatch, req[0], req[1]); rec.Code != want {
			t.Errorf("PATCH %s %s = %d, want %d", req[0], req[1], rec.Code, want)
		}
	}

	rec := get(t, h, path+"/export")
	var doc catalog.PackFile
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Disposition") != `attachment; filename=friday.json` ||
		json.Unmarshal(rec.Body.Bytes(), &doc) != nil || doc.Title != "Friday" || len(doc.Songs) != 2 {
		t.Errorf("GET export = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := get(t, h, "/api/v1/catalog/packs/classics/export"); rec.Code != http.StatusNotFound {
		t.Errorf("GET export of a curated pack = %d, want 404", rec.Code)
	}

	if rec := send(t, h, http.MethodDelete, "/api/v1/catalog/packs/mine/entries/nope", ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE an unknown song from mine = %d, want 404", rec.Code)
	}
	if rec := send(t, h, http.MethodDelete, "/api/v1/catalog/packs/mine/entries/queen-bohemian-rhapsody", ""); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE a song from mine = %d, want 204", rec.Code)
	}
	if rec := send(t, h, http.MethodPut, "/api/v1/catalog/packs/mine/entries/queen-bohemian-rhapsody", ""); rec.Code != http.StatusNotFound {
		t.Errorf("PUT a song in mine = %d, want 404", rec.Code)
	}
}
