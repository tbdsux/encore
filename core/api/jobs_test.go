package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
)

func TestJobRoutes(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	if rec := get(t, New(Options{}), "/api/v1/jobs"); rec.Code != http.StatusOK || rec.Body.String() != "{\"jobs\":[]}\n" {
		t.Errorf("jobs without a library = %d %s", rec.Code, rec.Body)
	}

	h := New(Options{Songs: db})
	queued := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "abba-dancing-queen"})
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
	if len(body.Jobs) != 2 || body.Jobs[1].ID != queued.ID || body.Jobs[1].Status != index.JobQueued {
		t.Fatalf("jobs = %+v, want the failed download then the queued %s", body.Jobs, queued.ID)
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
			index.Job{ID: "dl-1", Type: index.JobDownload, Status: index.JobQueued, CatalogID: "c", CreatedAt: at(0), UpdatedAt: at(0)},
			`{"id":"dl-1","type":"offline_download","status":"queued","catalogId":"c","createdAt":"2026-12-08T20:00:00Z","attempts":0}`,
		},
		{
			index.Job{ID: "dl-1", Type: index.JobDownload, Status: index.JobRunning, CatalogID: "c", CreatedAt: at(0), UpdatedAt: at(1), StartedAt: at(1), Attempts: 1},
			`{"id":"dl-1","type":"offline_download","status":"running","catalogId":"c","createdAt":"2026-12-08T20:00:00Z","startedAt":"2026-12-08T20:01:00Z","attempts":1}`,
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
	queued := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "queued"})
	done := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "second"})
	if err := index.FinishJob(t.Context(), db, done.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	// The running download fetches an upload the user picked: cancelled, no later Get fetches it.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO catalog (id, title, artist, entry) VALUES ('first', 'Song', 'Band', '{"videoId":"CCCCCCCCCCC"}')`); err != nil {
		t.Fatal(err)
	}
	// The catalog's loop does not run: Cancel finds nothing to stop, as for a job it has not claimed.
	h := New(Options{Songs: db, Catalog: catalog.New(db, nil, nil, nil)})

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
	c := catalog.New(db, nil, nil, nil)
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
	h := New(Options{Songs: db, Catalog: c})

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
	if got := jobStatuses(t, db); got[other.ID] != index.JobQueued {
		t.Fatalf("statuses after cancelling a pack = %v", got)
	}

	rec = postJSON(t, h, "/api/v1/jobs/cancel", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); rec.Code != http.StatusOK || err != nil || len(list.Jobs) != 1 {
		t.Fatalf("stop all = %d %s", rec.Code, rec.Body)
	}
	if got := jobStatuses(t, db); got[other.ID] != index.JobCancelled {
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
	failed := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "failed"})
	if err := index.FinishJob(t.Context(), db, failed.ID, index.JobFailed, "Could not reach LRCLIB for the lyrics.", ""); err != nil {
		t.Fatal(err)
	}
	done := addJob(t, db, index.Job{Type: index.JobDownload, CatalogID: "entry"})
	if err := index.FinishJob(t.Context(), db, done.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db, Catalog: catalog.New(db, nil, nil, nil)})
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
