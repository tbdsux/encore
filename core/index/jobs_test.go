package index

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestAddJob(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	add := func(j Job) Job {
		t.Helper()
		got, err := AddJob(ctx, db, j)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	first := add(Job{Type: JobDownload, SongID: "s1", Status: JobDone})
	if !regexp.MustCompile(`^dl-[0-9a-f]{16}$`).MatchString(first.ID) || first.Status != JobQueued || first.CreatedAt == 0 {
		t.Fatalf("AddJob = %+v, want a queued job with a dl- id", first)
	}
	if again := add(Job{Type: JobDownload, SongID: "s1"}); again.ID != first.ID {
		t.Errorf("second download for s1 = %s, want the queued %s", again.ID, first.ID)
	}
	if raised := add(Job{Type: JobDownload, SongID: "s1", Priority: 10}); raised.ID != first.ID || raised.Priority != 10 {
		t.Errorf("Get now = %+v, want %s raised to priority 10", raised, first.ID)
	}
	if kept := add(Job{Type: JobDownload, SongID: "s1", Priority: 5}); kept.Priority != 10 {
		t.Errorf("lower priority = %d, want 10 kept", kept.Priority)
	}
	// Do next on a job waiting out a requeue makes it run next, not after its wait.
	if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = ? WHERE id = ?`, time.Now().Add(time.Hour).UnixNano(), first.ID); err != nil {
		t.Fatal(err)
	}
	if now := add(Job{Type: JobDownload, SongID: "s1", Priority: 20}); now.NotBefore != 0 {
		t.Errorf("Get now on a waiting job = %+v, want its wait ended", now)
	}
	if other := add(Job{Type: JobDownload, SongID: "s2"}); other.ID == first.ID {
		t.Error("download for s2 reused s1's job")
	}
	dl := add(Job{Type: JobDownload, CatalogID: "queen-bohemian-rhapsody"})
	if !regexp.MustCompile(`^dl-[0-9a-f]{16}$`).MatchString(dl.ID) {
		t.Errorf("download id = %q, want dl-…", dl.ID)
	}
	if again := add(Job{Type: JobDownload, CatalogID: "queen-bohemian-rhapsody"}); again.ID != dl.ID {
		t.Errorf("second download = %s, want the queued %s", again.ID, dl.ID)
	}
	if named := add(Job{ID: "custom", Type: JobDownload, CatalogID: "abba-dancing-queen"}); named.ID != "custom" {
		t.Errorf("AddJob replaced the given id with %q", named.ID)
	}

	// A running job still blocks a duplicate; a finished one does not. The first, at priority 20,
	// runs first.
	claimed, _, err := NextJob(ctx, db, JobDownload)
	if err != nil {
		t.Fatal(err)
	}
	if again := add(Job{Type: JobDownload, SongID: claimed.SongID}); again.ID != claimed.ID || again.Status != JobRunning {
		t.Errorf("download while running = %+v, want the running %s", again, claimed.ID)
	}
	if err := FinishJob(ctx, db, claimed.ID, JobFailed, "No synced lyrics.", ""); err != nil {
		t.Fatal(err)
	}
	if retry := add(Job{Type: JobDownload, SongID: claimed.SongID}); retry.ID == claimed.ID {
		t.Error("download after a failed one reused the failed job")
	}

	for _, bad := range []Job{{Type: "nope", SongID: "s1"}, {Type: JobDownload}} {
		if _, err := AddJob(ctx, db, bad); err == nil {
			t.Errorf("AddJob(%+v) succeeded", bad)
		}
	}
}

func TestNextJob(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	var ids []string
	for _, j := range []Job{
		{Type: JobDownload, CatalogID: "old"},
		{Type: JobDownload, CatalogID: "new"},
		{Type: JobDownload, CatalogID: "urgent", Priority: 1},
	} {
		got, err := AddJob(ctx, db, j)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, got.ID)
	}
	for _, want := range []string{ids[2], ids[0], ids[1], ""} {
		j, ok, err := NextJob(ctx, db, JobDownload)
		if err != nil {
			t.Fatal(err)
		}
		if j.ID != want || ok != (want != "") || ok && j.Status != JobRunning {
			t.Fatalf("NextJob = %+v, %v; want %q running", j, ok, want)
		}
	}
}

func TestNextJobClaimsOnce(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	const n = 30
	for i := range n {
		if _, err := AddJob(ctx, db, Job{Type: JobDownload, CatalogID: string(rune('A' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	claimed := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				j, ok, err := NextJob(ctx, db, JobDownload)
				if err != nil {
					t.Error(err)
					return
				}
				if !ok {
					return
				}
				mu.Lock()
				claimed[j.ID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(claimed) != n {
		t.Errorf("claimed %d jobs, want %d", len(claimed), n)
	}
	for id, times := range claimed {
		if times != 1 {
			t.Errorf("job %s claimed %d times", id, times)
		}
	}
}

func TestJobLifecycle(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	dl, err := AddJob(ctx, db, Job{Type: JobDownload, CatalogID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if j, ok, err := ActiveJob(ctx, db, JobDownload, "", "c1"); err != nil || !ok || j.ID != dl.ID {
		t.Errorf("ActiveJob(c1) = %+v, %v, %v; want %s", j, ok, err, dl.ID)
	}
	if _, ok, err := ActiveJob(ctx, db, JobDownload, "", ""); err != nil || ok {
		t.Errorf("ActiveJob with no ids = %v, %v; want none", ok, err)
	}

	if _, _, err := NextJob(ctx, db, JobDownload); err != nil {
		t.Fatal(err)
	}
	if err := RequeueRunning(ctx, db); err != nil {
		t.Fatal(err)
	}
	if j, _, err := ActiveJob(ctx, db, JobDownload, "", "c1"); err != nil || j.Status != JobQueued {
		t.Errorf("after RequeueRunning = %+v, %v; want queued", j, err)
	}

	if err := FinishJob(ctx, db, dl.ID, JobDone, "", "song-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ActiveJob(ctx, db, JobDownload, "", "c1"); err != nil || ok {
		t.Errorf("ActiveJob after done = %v, %v; want none", ok, err)
	}
	for _, by := range [][2]string{{"", "c1"}, {"song-1", ""}} {
		j, ok, err := LatestJob(ctx, db, JobDownload, by[0], by[1])
		if err != nil || !ok || j.ID != dl.ID || j.Status != JobDone || j.SongID != "song-1" {
			t.Errorf("LatestJob(%q, %q) = %+v, %v, %v; want %s done with song-1", by[0], by[1], j, ok, err, dl.ID)
		}
	}
	if _, ok, err := LatestJob(ctx, db, JobDownload, "", "c2"); err != nil || ok {
		t.Errorf("LatestJob(c2) = %v, %v; want none", ok, err)
	}

	// A failure keeps the song a job already named.
	if err := FinishJob(ctx, db, dl.ID, JobFailed, "Broke.", ""); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := LatestJob(ctx, db, JobDownload, "", "c1"); j.Error != "Broke." || j.SongID != "song-1" {
		t.Errorf("after failing = %+v, want error Broke. and song-1", j)
	}
	if err := FinishJob(ctx, db, "missing", JobDone, "", ""); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("FinishJob(missing) = %v, want sql.ErrNoRows", err)
	}
	if err := FinishJob(ctx, db, dl.ID, JobQueued, "", ""); err == nil {
		t.Error("FinishJob accepted status queued")
	}
}

func TestListJobs(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	if jobs, err := ListJobs(ctx, db, 10); err != nil || jobs == nil || len(jobs) != 0 {
		t.Fatalf("ListJobs on an empty queue = %v, %v; want an empty list", jobs, err)
	}
	var ids []string
	for _, song := range []string{"a", "b", "c"} {
		j, err := AddJob(ctx, db, Job{Type: JobDownload, CatalogID: song})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	jobs, err := ListJobs(ctx, db, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].ID != ids[2] || jobs[2].ID != ids[0] {
		t.Errorf("ListJobs(2) = %+v, want every queued job, newest first", jobs)
	}
}

// A long queue runs its oldest job: the list has it, and the failed jobs Retry failed queues,
// however many newer jobs there are.
func TestListJobsKeepsActiveAndRetryable(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	failed := addJob(t, db, Job{Type: JobDownload, CatalogID: "old"})
	claim(t, db)
	if err := FinishJob(ctx, db, failed.ID, JobFailed, "Broke.", ""); err != nil {
		t.Fatal(err)
	}
	done := addJob(t, db, Job{Type: JobDownload, CatalogID: "done"})
	claim(t, db)
	if err := FinishJob(ctx, db, done.ID, JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		addJob(t, db, Job{Type: JobDownload, CatalogID: fmt.Sprint("c", i)})
	}
	running := claim(t, db)
	jobs, err := ListJobs(ctx, db, 2)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, j := range jobs {
		got = append(got, j.ID)
	}
	if len(jobs) != 6 || !slices.Contains(got, running.ID) || !slices.Contains(got, failed.ID) || slices.Contains(got, done.ID) {
		t.Errorf("ListJobs(2) = %q, want the 5 downloads (%s running) and the failed %s, not the done %s", got, running.ID, failed.ID, done.ID)
	}
}

// claim claims the next download, failing the test when there is none.
func claim(t *testing.T, db *sql.DB) Job {
	t.Helper()
	j, ok, err := NextJob(t.Context(), db, JobDownload)
	if err != nil || !ok {
		t.Fatalf("NextJob = %v, %v; want a job", ok, err)
	}
	return j
}

func addJob(t *testing.T, db *sql.DB, j Job) Job {
	t.Helper()
	got, err := AddJob(t.Context(), db, j)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func jobByID(t *testing.T, db *sql.DB, id string) Job {
	t.Helper()
	jobs, err := ListJobs(t.Context(), db, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("no job %s", id)
	return Job{}
}

func TestRequeue(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	queued := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	if err := Requeue(ctx, db, queued.ID, time.Time{}, "x"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Requeue(queued) = %v, want sql.ErrNoRows", err)
	}
	if err := Requeue(ctx, db, "missing", time.Time{}, "x"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Requeue(missing) = %v, want sql.ErrNoRows", err)
	}

	before := time.Now().UnixNano()
	j := claim(t, db)
	if j.Attempts != 1 || j.StartedAt < before || j.StartedAt != j.UpdatedAt {
		t.Errorf("claimed = %+v, want attempt 1 started now", j)
	}
	if err := Requeue(ctx, db, j.ID, time.Now().Add(time.Hour), "LRCLIB is busy."); err != nil {
		t.Fatal(err)
	}
	if got := jobByID(t, db, j.ID); got.Status != JobQueued || got.Error != "LRCLIB is busy." || got.NotBefore <= time.Now().UnixNano() || got.Attempts != 1 || got.Stops != 0 {
		t.Errorf("after Requeue = %+v, want queued an hour out with the message", got)
	}
	if _, ok, err := NextJob(ctx, db, JobDownload); err != nil || ok {
		t.Errorf("NextJob while waiting = %v, %v; want none", ok, err)
	}
	// A job waiting for later does not hold back one that may run now.
	other := addJob(t, db, Job{Type: JobDownload, CatalogID: "c2"})
	if got := claim(t, db); got.ID != other.ID {
		t.Errorf("NextJob = %s, want %s past the waiting one", got.ID, other.ID)
	}

	if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = ? WHERE id = ?`, time.Now().Add(-time.Second).UnixNano(), j.ID); err != nil {
		t.Fatal(err)
	}
	if again := claim(t, db); again.ID != j.ID || again.Attempts != 2 || again.Error != "" {
		t.Errorf("claim after the wait = %+v, want %s on attempt 2 with the message cleared", again, j.ID)
	}
}

func TestRelease(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	j := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	if err := Release(ctx, db, j.ID, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Release(queued) = %v, want sql.ErrNoRows", err)
	}
	claim(t, db)
	if err := Release(ctx, db, j.ID, "Music folder not connected."); err != nil {
		t.Fatal(err)
	}
	if got := jobByID(t, db, j.ID); got.Status != JobQueued || got.Attempts != 0 || got.Error != "Music folder not connected." {
		t.Errorf("after Release = %+v, want queued with the claim not counted", got)
	}
}

func TestRequeueRunningCapsStops(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	j := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	// Waits count claims, not crashes: after two, one crash still queues the job again.
	for range 2 {
		if err := Requeue(ctx, db, claim(t, db).ID, time.Time{}, "Waiting."); err != nil {
			t.Fatal(err)
		}
	}
	for crash := 1; crash <= 3; crash++ {
		claim(t, db)
		if err := RequeueRunning(ctx, db); err != nil {
			t.Fatal(err)
		}
		got := jobByID(t, db, j.ID)
		if crash < 3 && (got.Status != JobQueued || got.Stops != crash) {
			t.Errorf("after crash %d = %+v, want queued", crash, got)
		}
		if crash == 3 && (got.Status != JobFailed || got.Error != "Encore stopped during this job three times; it was not tried again.") {
			t.Errorf("after crash 3 = %+v, want failed for good", got)
		}
	}
	if got, err := RetryFailed(ctx, db, JobDownload); err != nil || len(got) != 1 || got[0].Stops != 0 || got[0].Attempts != 0 {
		t.Errorf("RetryFailed = %+v, %v; want the job with no attempts or stops", got, err)
	}
}

func TestCancelJob(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	running := addJob(t, db, Job{Type: JobDownload, CatalogID: "c2"})
	claim(t, db)
	queued := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	for _, id := range []string{queued.ID, running.ID} {
		j, err := CancelJob(ctx, db, id)
		if err != nil || j.ID != id || j.Status != JobCancelled {
			t.Errorf("CancelJob(%s) = %+v, %v; want it cancelled", id, j, err)
		}
		if _, err := CancelJob(ctx, db, id); !errors.Is(err, ErrFinished) {
			t.Errorf("CancelJob(%s) again = %v, want ErrFinished", id, err)
		}
		if err := FinishJob(ctx, db, id, JobDone, "", ""); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("FinishJob(cancelled %s) = %v, want sql.ErrNoRows", id, err)
		}
	}
	if _, err := CancelJob(ctx, db, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("CancelJob(missing) = %v, want sql.ErrNoRows", err)
	}
	done := addJob(t, db, Job{Type: JobDownload, CatalogID: "c3"})
	if err := FinishJob(ctx, db, done.ID, JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := CancelJob(ctx, db, done.ID); !errors.Is(err, ErrFinished) {
		t.Errorf("CancelJob(done) = %v, want ErrFinished", err)
	}
	// A cancelled job does not block queuing the same work again.
	if again := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"}); again.ID == queued.ID || again.Status != JobQueued {
		t.Errorf("AddJob after cancel = %+v, want a new queued job", again)
	}
}

func TestCancelJobs(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	dl1 := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	dl2 := addJob(t, db, Job{Type: JobDownload, CatalogID: "c2"})
	dl3 := addJob(t, db, Job{Type: JobDownload, CatalogID: "c3"})
	claim(t, db)                                                 // dl1 runs
	loose := addJob(t, db, Job{Type: JobDownload, SongID: "s9"}) // no catalog entry: only Stop all cancels it

	ids := func(jobs []Job) []string {
		var out []string
		for _, j := range jobs {
			if j.Status != JobCancelled {
				t.Errorf("returned %+v, want it cancelled", j)
			}
			out = append(out, j.ID)
		}
		slices.Sort(out)
		return out
	}
	cancel := func(catalogIDs []string, want ...string) {
		t.Helper()
		got, err := CancelJobs(ctx, db, catalogIDs)
		if err != nil || got == nil {
			t.Fatalf("CancelJobs(%q) = %v, %v", catalogIDs, got, err)
		}
		slices.Sort(want)
		if !slices.Equal(ids(got), want) {
			t.Errorf("CancelJobs(%q) = %q, want %q", catalogIDs, ids(got), want)
		}
	}
	cancel([]string{"c1", "c2"}, dl1.ID, dl2.ID)
	cancel([]string{})
	cancel(nil, dl3.ID, loose.ID)
	cancel(nil)
	if active, err := HasActiveJobs(ctx, db, JobDownload); err != nil || active {
		t.Errorf("HasActiveJobs after Stop all = %v, %v; want false", active, err)
	}
}

func TestRetryFailed(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	fail := func(j Job) Job {
		t.Helper()
		j, err := AddJob(ctx, db, j)
		if err == nil {
			_, _, err = NextJob(ctx, db, j.Type) // the only queued job of its type
		}
		if err == nil {
			err = FinishJob(ctx, db, j.ID, JobFailed, "Broke.", "")
		}
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	fail(Job{Type: JobDownload, CatalogID: "c1"}) // superseded by the newer failure below
	newest := fail(Job{Type: JobDownload, CatalogID: "c1"})
	fail(Job{Type: JobDownload, CatalogID: "c2"}) // superseded by a newer done job
	addJob(t, db, Job{Type: JobDownload, CatalogID: "c2"})
	if err := FinishJob(ctx, db, claim(t, db).ID, JobDone, "", "s2"); err != nil {
		t.Fatal(err)
	}

	got, err := RetryFailed(ctx, db, JobDownload)
	if err != nil || len(got) != 1 || got[0].ID != newest.ID {
		t.Fatalf("RetryFailed = %+v, %v; want only %s", got, err, newest.ID)
	}
	if j := got[0]; j.Status != JobQueued || j.Attempts != 0 || j.NotBefore != 0 || j.Error != "" {
		t.Errorf("retried %+v, want queued afresh", j)
	}
	if again, err := RetryFailed(ctx, db, JobDownload); err != nil || again == nil || len(again) != 0 {
		t.Errorf("RetryFailed with none failed = %v, %v; want an empty list", again, err)
	}
}

func TestHasActiveJobs(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	if active, err := HasActiveJobs(ctx, db, JobDownload); err != nil || active {
		t.Errorf("HasActiveJobs on an empty queue = %v, %v", active, err)
	}
	j := addJob(t, db, Job{Type: JobDownload, CatalogID: "c1"})
	if active, err := HasActiveJobs(ctx, db, JobDownload); err != nil || !active {
		t.Errorf("HasActiveJobs with a queued job = %v, %v", active, err)
	}
	claim(t, db)
	if err := FinishJob(ctx, db, j.ID, JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	if active, err := HasActiveJobs(ctx, db, JobDownload); err != nil || active {
		t.Errorf("HasActiveJobs after the job ended = %v, %v", active, err)
	}
}

// Migration 3 keeps a version 2 queue and gives its jobs no attempts, wait, start or stops.
func TestMigration3(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "encore.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		migrations[0], migrations[1], `PRAGMA user_version = 2`,
		`INSERT INTO jobs (id, type, status, catalog_id, created_at, updated_at) VALUES ('dl-1', 'offline_download', 'queued', 'c1', 1, 1)`,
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
	if j := jobByID(t, db, "dl-1"); j.Status != JobQueued || j.Attempts != 0 || j.NotBefore != 0 || j.StartedAt != 0 || j.Stops != 0 {
		t.Errorf("migrated job = %+v, want it queued with no attempts", j)
	}
	if j := claim(t, db); j.ID != "dl-1" || j.Attempts != 1 {
		t.Errorf("claimed %+v, want dl-1 on attempt 1", j)
	}
}

// Migration 8 drops the AI upgrades a version 7 queue holds, which the ai-separator CLI took
// over, and keeps its downloads.
func TestMigration8(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "encore.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range append(slices.Clone(migrations[:7]), `PRAGMA user_version = 7`,
		`INSERT INTO jobs (id, type, status, song_id, catalog_id, created_at, updated_at, align_only) VALUES
			('ai-1', 'ai_upgrade', 'failed', 's1', '', 1, 1, 1), ('dl-1', 'offline_download', 'queued', '', 'c1', 2, 2, 0)`,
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
	if jobs, err := ListJobs(ctx, db, 10); err != nil || len(jobs) != 1 || jobs[0].ID != "dl-1" {
		t.Errorf("jobs after migration 8 = %+v, %v; want only dl-1", jobs, err)
	}
}

// Every writer (rescans, both job loops, the API) shares one database; none may fail with
// SQLITE_BUSY when they meet.
func TestConcurrentWriters(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t)
	const n = 40
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := range n {
				id := fmt.Sprintf("%d-%d", w, i)
				if err := PutSong(ctx, db, Song{ID: id, Path: "/m/" + id, Manifest: []byte(`{}`)}); err != nil {
					t.Errorf("PutSong: %v", err)
					return
				}
				j, err := AddJob(ctx, db, Job{Type: JobDownload, CatalogID: id})
				if err != nil {
					t.Errorf("AddJob: %v", err)
					return
				}
				if i%3 == 0 {
					if _, err := CancelJob(ctx, db, j.ID); err != nil && !errors.Is(err, ErrFinished) {
						t.Errorf("CancelJob: %v", err)
						return
					}
				}
				if next, ok, err := NextJob(ctx, db, JobDownload); err != nil {
					t.Errorf("NextJob: %v", err)
					return
				} else if ok {
					if err := FinishJob(ctx, db, next.ID, JobDone, "", ""); err != nil {
						t.Errorf("FinishJob: %v", err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
}
