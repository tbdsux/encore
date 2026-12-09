package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
)

func TestJobRoutes(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db := testDB(t)
	testBundle(t, db, filepath.Join(dir, "Song.ksong"), "01JF8Z5Q4N2V7XK3M9T6R8W0YC")
	if err := index.PutSong(ctx, db, index.Song{ID: "01JF8Z5Q4N2V7XK3M9T6R8W0YD", Path: filepath.Join(dir, "Loose.mp3"), Title: "Loose", Artist: "Band", Manifest: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	upgrade := func(h http.Handler, id string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/jobs/ai/"+id+"/upgrade-now", nil))
		return rec
	}
	if rec := get(t, New(Options{}), "/api/v1/jobs"); rec.Code != http.StatusOK || rec.Body.String() != "{\"jobs\":[]}\n" {
		t.Errorf("jobs without a library = %d %s", rec.Code, rec.Body)
	}
	if rec := upgrade(New(Options{Songs: db}), "01JF8Z5Q4N2V7XK3M9T6R8W0YC"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("upgrade-now without an AI worker = %d, want 503", rec.Code)
	}

	h := New(Options{Songs: db, AI: ai.NewRunner(db, []string{"ai-separator"})})
	for id, want := range map[string]int{"01JF8Z5Q4N2V7XK3M9T6R8W0YE": http.StatusNotFound, "01JF8Z5Q4N2V7XK3M9T6R8W0YD": http.StatusConflict} {
		if rec := upgrade(h, id); rec.Code != want || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("upgrade-now %s = %d %s, want %d", id, rec.Code, rec.Body, want)
		}
	}
	var first, again Job
	for _, job := range []*Job{&first, &again} {
		rec := upgrade(h, "01JF8Z5Q4N2V7XK3M9T6R8W0YC")
		if err := json.Unmarshal(rec.Body.Bytes(), job); rec.Code != http.StatusAccepted || err != nil {
			t.Fatalf("upgrade-now = %d %s", rec.Code, rec.Body)
		}
	}
	if first.Type != index.JobUpgrade || first.Status != index.JobQueued || first.SongID != "01JF8Z5Q4N2V7XK3M9T6R8W0YC" || again.ID != first.ID {
		t.Errorf("upgrade-now = %+v then %+v, want one queued ai_upgrade", first, again)
	}

	dl, err := index.AddJob(ctx, db, index.Job{Type: index.JobDownload, CatalogID: "queen-bohemian-rhapsody"})
	if err != nil {
		t.Fatal(err)
	}
	if err := index.FinishJob(ctx, db, dl.ID, index.JobFailed, "No synced lyrics found.", ""); err != nil {
		t.Fatal(err)
	}
	rec := get(t, h, "/api/v1/jobs")
	var body struct{ Jobs []Job }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("jobs = %d %s", rec.Code, rec.Body)
	}
	if len(body.Jobs) != 2 || body.Jobs[1] != first {
		t.Fatalf("jobs = %+v, want the failed download then %+v", body.Jobs, first)
	}
	failed := body.Jobs[0]
	if failed.CreatedAt.IsZero() || failed.FinishedAt.Before(failed.CreatedAt) {
		t.Errorf("failed job times = %+v", failed)
	}
	failed.CreatedAt, failed.FinishedAt = time.Time{}, time.Time{}
	if want := (Job{ID: dl.ID, Type: index.JobDownload, Status: index.JobFailed, CatalogID: "queen-bohemian-rhapsody", Error: "No synced lyrics found."}); failed != want {
		t.Errorf("failed job = %+v, want %+v", failed, want)
	}
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := index.Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// testBundle writes a .ksong folder bundle with the given song id at path and indexes it.
func testBundle(t *testing.T, db *sql.DB, path, id string) {
	t.Helper()
	manifest := `{"schemaVersion":1,"id":"` + id + `","title":"Song","artist":"Band","durationMs":1000,
		"assets":{"baseAudio":{"path":"audio.opus","mimeType":"audio/ogg","sizeBytes":5,"sha256":"x"}}}`
	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"manifest.json": manifest, "audio.opus": "audio"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := library.IndexBundle(t.Context(), db, path); err != nil {
		t.Fatal(err)
	}
}

func postJSON(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body)))
	return rec
}

func addJob(t *testing.T, db *sql.DB, j index.Job) index.Job {
	t.Helper()
	j, err := index.AddJob(t.Context(), db, j)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// jobStatuses returns each job's status by id.
func jobStatuses(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	jobs, err := index.ListJobs(t.Context(), db, 100)
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, j := range jobs {
		statuses[j.ID] = j.Status
	}
	return statuses
}

func TestJobJSON(t *testing.T) {
	at := func(minute int) int64 { return time.Date(2026, 12, 8, 20, minute, 0, 0, time.UTC).UnixNano() }
	for _, tc := range []struct {
		job  index.Job
		want string
	}{
		{
			index.Job{ID: "ai-1", Type: index.JobUpgrade, Status: index.JobQueued, SongID: "s", CreatedAt: at(0), UpdatedAt: at(0)},
			`{"id":"ai-1","type":"ai_upgrade","status":"queued","songId":"s","createdAt":"2026-12-08T20:00:00Z","attempts":0}`,
		},
		{
			index.Job{ID: "ai-1", Type: index.JobUpgrade, Status: index.JobRunning, SongID: "s", CreatedAt: at(0), UpdatedAt: at(1), StartedAt: at(1), Attempts: 1},
			`{"id":"ai-1","type":"ai_upgrade","status":"running","songId":"s","createdAt":"2026-12-08T20:00:00Z","startedAt":"2026-12-08T20:01:00Z","attempts":1}`,
		},
		{
			index.Job{ID: "ai-2", Type: index.JobUpgrade, Status: index.JobQueued, SongID: "s", CreatedAt: at(0), UpdatedAt: at(0), AlignOnly: true},
			`{"id":"ai-2","type":"ai_upgrade","status":"queued","songId":"s","createdAt":"2026-12-08T20:00:00Z","attempts":0,"resync":true}`,
		},
		{
			index.Job{ID: "dl-1", Type: index.JobDownload, Status: index.JobCancelled, CatalogID: "c", Error: "Waiting.", CreatedAt: at(0), UpdatedAt: at(5), StartedAt: at(1), Attempts: 2},
			`{"id":"dl-1","type":"offline_download","status":"cancelled","catalogId":"c","error":"Waiting.","createdAt":"2026-12-08T20:00:00Z","startedAt":"2026-12-08T20:01:00Z","finishedAt":"2026-12-08T20:05:00Z","attempts":2}`,
		},
		// The done job catalog.Enqueue makes up for an entry already in the library has no times.
		{
			index.Job{ID: "dl-c", Type: index.JobDownload, Status: index.JobDone, SongID: "s", CatalogID: "c"},
			`{"id":"dl-c","type":"offline_download","status":"done","songId":"s","catalogId":"c","attempts":0}`,
		},
	} {
		if b, err := json.Marshal(toJobJSON(tc.job)); err != nil || string(b) != tc.want {
			t.Errorf("toJobJSON(%+v) = %s, %v; want %s", tc.job, b, err, tc.want)
		}
	}
}

func TestCancelJob(t *testing.T) {
	db := testDB(t)
	running := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "first"})
	if j, ok, err := index.NextJob(t.Context(), db, index.JobDownload); err != nil || !ok || j.ID != running.ID {
		t.Fatalf("NextJob = %+v, %v, %v", j, ok, err)
	}
	queued := addJob(t, db, index.Job{Type: index.JobUpgrade, SongID: "song"})
	done := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "second"})
	if err := index.FinishJob(t.Context(), db, done.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	// The running download fetches an upload the user picked: cancelled, no later Get fetches it.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO catalog (id, title, artist, entry) VALUES ('first', 'Song', 'Band', '{"videoId":"CCCCCCCCCCC"}')`); err != nil {
		t.Fatal(err)
	}
	// Neither loop runs: Cancel finds nothing to stop, as for a job they have not claimed.
	h := New(Options{Songs: db, AI: ai.NewRunner(db, nil), Catalog: catalog.New(db, nil, nil, nil, nil)})

	var j Job
	rec := postJSON(t, h, "/api/v1/jobs/"+running.ID+"/cancel", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &j); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("cancel running = %d %s", rec.Code, rec.Body)
	}
	if j.ID != running.ID || j.Status != index.JobCancelled || j.Attempts != 1 || j.StartedAt.IsZero() || j.FinishedAt.Before(j.StartedAt) {
		t.Errorf("cancel running = %+v", j)
	}
	if rec := postJSON(t, h, "/api/v1/jobs/"+queued.ID+"/cancel", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"cancelled"`) {
		t.Errorf("cancel queued = %d %s", rec.Code, rec.Body)
	}
	for path, want := range map[string]int{
		"/api/v1/jobs/" + running.ID + "/cancel": http.StatusConflict,
		"/api/v1/jobs/" + done.ID + "/cancel":    http.StatusConflict,
		"/api/v1/jobs/dl-unknown/cancel":         http.StatusNotFound,
	} {
		if rec := postJSON(t, h, path, ""); rec.Code != want || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("POST %s = %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
	if got := jobStatuses(t, db); got[running.ID] != index.JobCancelled || got[queued.ID] != index.JobCancelled || got[done.ID] != index.JobDone {
		t.Errorf("statuses = %v", got)
	}
	var pick sql.NullString
	if err := db.QueryRowContext(t.Context(), `SELECT json_extract(entry, '$.videoId') FROM catalog WHERE id = 'first'`).Scan(&pick); err != nil || pick.Valid {
		t.Errorf("pick after its fetch was cancelled = %v, %v; want none", pick, err)
	}
	if rec := postJSON(t, New(Options{}), "/api/v1/jobs/dl-unknown/cancel", ""); rec.Code != http.StatusNotFound {
		t.Errorf("cancel without a library = %d, want 404", rec.Code)
	}
}

func TestCancelJobs(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	c := catalog.New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	duets, err := c.Search(ctx, catalog.Query{Pack: "duets", Limit: 1})
	if err != nil || len(duets) != 1 {
		t.Fatalf("a duet = %+v, %v", duets, err)
	}
	duet := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: duets[0].ID})
	if _, _, err := index.NextJob(ctx, db, index.JobDownload); err != nil { // running, as the catalog would
		t.Fatal(err)
	}
	other := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "not-in-a-pack"})
	upgrade := addJob(t, db, index.Job{Type: index.JobUpgrade, SongID: "song"})
	h := New(Options{Songs: db, AI: ai.NewRunner(db, nil), Catalog: c})

	var list struct{ Jobs []Job }
	rec := postJSON(t, h, "/api/v1/jobs/cancel", `{"pack":"duets"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil ||
		len(list.Jobs) != 1 || list.Jobs[0].ID != duet.ID || list.Jobs[0].Status != index.JobCancelled {
		t.Fatalf("cancel duets = %d %s", rec.Code, rec.Body)
	}
	// The pack has no active job left: nothing else is cancelled.
	if rec := postJSON(t, h, "/api/v1/jobs/cancel", `{"pack":"duets"}`); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"jobs":[]}` {
		t.Errorf("cancel duets again = %d %s", rec.Code, rec.Body)
	}
	for body, want := range map[string]int{
		`{"pack":"no-such-pack"}`: http.StatusNotFound,
		`{"pack":""}`:             http.StatusBadRequest,
		`{"pack":1}`:              http.StatusBadRequest,
		`{"all":true}`:            http.StatusBadRequest,
	} {
		if rec := postJSON(t, h, "/api/v1/jobs/cancel", body); rec.Code != want || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("cancel %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if got := jobStatuses(t, db); got[other.ID] != index.JobQueued || got[upgrade.ID] != index.JobQueued {
		t.Fatalf("statuses after cancelling a pack = %v", got)
	}

	rec = postJSON(t, h, "/api/v1/jobs/cancel", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil || len(list.Jobs) != 2 {
		t.Fatalf("stop all = %d %s", rec.Code, rec.Body)
	}
	if got := jobStatuses(t, db); got[other.ID] != index.JobCancelled || got[upgrade.ID] != index.JobCancelled {
		t.Errorf("statuses after stop all = %v", got)
	}
	for _, h := range []http.Handler{h, New(Options{})} {
		if rec := postJSON(t, h, "/api/v1/jobs/cancel", "{}"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"jobs":[]}` {
			t.Errorf("stop all with nothing to stop = %d %s", rec.Code, rec.Body)
		}
	}
	if rec := postJSON(t, New(Options{}), "/api/v1/jobs/cancel", `{"pack":"duets"}`); rec.Code != http.StatusNotFound {
		t.Errorf("cancel a pack without a catalog = %d, want 404", rec.Code)
	}
}

func TestRetryFailed(t *testing.T) {
	db := testDB(t)
	failed := addJob(t, db, index.Job{Type: index.JobUpgrade, SongID: "song"})
	if err := index.FinishJob(t.Context(), db, failed.ID, index.JobFailed, "The AI worker failed.", ""); err != nil {
		t.Fatal(err)
	}
	done := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "entry"})
	if err := index.FinishJob(t.Context(), db, done.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, AI: ai.NewRunner(db, nil), Catalog: catalog.New(db, nil, nil, nil, nil)})
	var list struct{ Jobs []Job }
	rec := postJSON(t, h, "/api/v1/jobs/retry-failed", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil || len(list.Jobs) != 1 {
		t.Fatalf("retry failed = %d %s", rec.Code, rec.Body)
	}
	if j := list.Jobs[0]; j.ID != failed.ID || j.Status != index.JobQueued || j.Error != "" || j.Attempts != 0 || !j.FinishedAt.IsZero() {
		t.Errorf("retried job = %+v", j)
	}
	for _, h := range []http.Handler{h, New(Options{})} {
		if rec := postJSON(t, h, "/api/v1/jobs/retry-failed", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"jobs":[]}` {
			t.Errorf("retry with nothing failed = %d %s", rec.Code, rec.Body)
		}
	}
}

// Without the AI worker nothing runs ai_upgrade jobs: they are not listed, and a retry leaves them.
func TestJobsWithoutTheWorker(t *testing.T) {
	db := testDB(t)
	var failed []index.Job
	for _, j := range []index.Job{{Type: index.JobUpgrade, SongID: "song"}, {Type: index.JobDownload, CatalogID: "entry"}} {
		j = addJob(t, db, j)
		if err := index.FinishJob(t.Context(), db, j.ID, index.JobFailed, "Broke.", ""); err != nil {
			t.Fatal(err)
		}
		failed = append(failed, j)
	}
	h := New(Options{Songs: db})
	var listed, retried struct{ Jobs []Job }
	if err := json.Unmarshal(get(t, h, "/api/v1/jobs").Body.Bytes(), &listed); err != nil || len(listed.Jobs) != 1 || listed.Jobs[0].ID != failed[1].ID {
		t.Errorf("jobs = %+v, %v; want only the download", listed.Jobs, err)
	}
	if err := json.Unmarshal(postJSON(t, h, "/api/v1/jobs/retry-failed", "").Body.Bytes(), &retried); err != nil || len(retried.Jobs) != 1 || retried.Jobs[0].ID != failed[1].ID {
		t.Errorf("retried = %+v, %v; want only the download", retried.Jobs, err)
	}
	if got := jobStatuses(t, db)[failed[0].ID]; got != index.JobFailed {
		t.Errorf("upgrade after a retry without the worker = %s, want failed", got)
	}
}

// A long queue runs its oldest job; GET /jobs still has it, for the strip and its row's Cancel.
func TestJobsListsTheRunningJob(t *testing.T) {
	db := testDB(t)
	for i := range 120 {
		addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: strconv.Itoa(i)})
	}
	running, _, err := index.NextJob(t.Context(), db, index.JobDownload)
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Jobs []Job }
	if err := json.Unmarshal(get(t, New(Options{Songs: db}), "/api/v1/jobs").Body.Bytes(), &list); err != nil || len(list.Jobs) != 120 {
		t.Fatalf("jobs = %d, %v; want all 120", len(list.Jobs), err)
	}
	if last := list.Jobs[len(list.Jobs)-1]; last.ID != running.ID || last.Status != index.JobRunning {
		t.Errorf("oldest job = %+v, want the running %s", last, running.ID)
	}
}

func TestCancelStopsTheRunningUpgrade(t *testing.T) {
	dir := t.TempDir()
	db := testDB(t)
	testBundle(t, db, filepath.Join(dir, "One.ksong"), "01JF8Z5Q4N2V7XK3M9T6R8W0YC")
	testBundle(t, db, filepath.Join(dir, "Two.ksong"), "01JF8Z5Q4N2V7XK3M9T6R8W0YD")
	started := filepath.Join(dir, "started")
	worker := filepath.Join(dir, "ai-separator")
	script := "#!/bin/sh\n" + `[ "$1" = --check ] && { echo '{"ok":true,"device":"cpu"}'; exit 0; }
echo job >> '` + started + `'
exec sleep 30
`
	if err := os.WriteFile(worker, []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in for the AI worker
		t.Fatal(err)
	}
	r := ai.NewRunner(db, []string{worker})
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(ran)
	}()
	t.Cleanup(func() { stop(); <-ran })
	first, err := r.Enqueue(t.Context(), "01JF8Z5Q4N2V7XK3M9T6R8W0YC", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Enqueue(t.Context(), "01JF8Z5Q4N2V7XK3M9T6R8W0YD", false); err != nil {
		t.Fatal(err)
	}
	// jobsStarted waits until the worker started n jobs.
	jobsStarted := func(n int, why string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			b, _ := os.ReadFile(started)
			if strings.Count(string(b), "job") >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal(why)
			}
		}
	}
	jobsStarted(1, "the first upgrade never started")
	h := New(Options{Songs: db, AI: r})
	if rec := postJSON(t, h, "/api/v1/jobs/"+first.ID+"/cancel", ""); rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body)
	}
	// The runner runs one job at a time: the second starts once the first's worker is stopped.
	jobsStarted(2, "the cancelled upgrade's worker kept running")
	if got := jobStatuses(t, db)[first.ID]; got != index.JobCancelled {
		t.Errorf("cancelled job ended %s", got)
	}
}
