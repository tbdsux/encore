package index

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Job is one persisted download or AI job (openapi.yaml#/components/schemas/Job, minus results).
type Job struct {
	ID, Type, Status, SongID, CatalogID, Error string // Error also says why a queued job waits
	Priority                                   int
	Attempts                                   int  // claims since it was queued or retried, less those Released
	Stops                                      int  // times Encore crashed or its worker was killed during it
	AlignOnly                                  bool // an ai_upgrade that only aligns the lyrics again with the song's stems
	// Unix nanoseconds. UpdatedAt is when a done, failed or cancelled job finished; NotBefore (0:
	// now) is when a requeued job may run again; StartedAt (0: never) is its last claim.
	CreatedAt, UpdatedAt, NotBefore, StartedAt int64
}

// Job types and statuses, as the jobs table and the API spell them.
const (
	JobDownload  = "offline_download"
	JobUpgrade   = "ai_upgrade"
	JobQueued    = "queued"
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// ErrFinished means the job is already done, failed or cancelled.
var ErrFinished = errors.New("index: the job already finished")

// maxStops is how many crashes during a job fail it for good.
const maxStops = 3

// jobPrefixes starts each job type's ids, so a log line's id tells what kind of job it is.
var jobPrefixes = map[string]string{JobDownload: "dl", JobUpgrade: "ai"}

const jobColumns = `id, type, status, song_id, catalog_id, error, priority, created_at, updated_at, attempts, not_before, started_at, stops, align_only`

// newest matches a job (the table aliased jobs) that no newer job of its type for the same catalog
// entry or, without one, song followed.
const newest = `NOT EXISTS (SELECT 1 FROM jobs AS n WHERE n.type = jobs.type
	AND ((jobs.catalog_id != '' AND n.catalog_id = jobs.catalog_id) OR (jobs.catalog_id = '' AND n.song_id = jobs.song_id))
	AND (n.created_at > jobs.created_at OR (n.created_at = jobs.created_at AND n.rowid > jobs.rowid)))`

// ofTypes matches jobs whose type is in a JSON array of types (the argument, from typeList).
const ofTypes = `type IN (SELECT value FROM json_each(?))`

func typeList(types []string) string {
	b, _ := json.Marshal(types) // a []string always marshals
	return string(b)
}

// forTarget matches jobs for a song or a catalog entry (args: songID, songID, catalogID,
// catalogID); an empty id matches nothing.
const forTarget = `((? != '' AND song_id = ?) OR (? != '' AND catalog_id = ?))`

// AddJob queues j (ID, Type and SongID or CatalogID set; Status forced to queued) unless a queued
// or running job of the same type for the same song (ai_upgrade) or catalog entry
// (offline_download) exists, in which case it returns that one. A priority above the existing
// queued job's raises it and ends any wait: the user asked for this one now.
func AddJob(ctx context.Context, db *sql.DB, j Job) (Job, error) {
	prefix, ok := jobPrefixes[j.Type]
	if !ok {
		return Job{}, fmt.Errorf("index: unknown job type %q", j.Type)
	}
	if j.SongID == "" && j.CatalogID == "" {
		return Job{}, errors.New("index: a job needs a song or a catalog entry")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixNano()
	// Writing first takes SQLite's write lock, so no other AddJob or NextJob slips in between the
	// check below and the insert.
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET priority = ?, not_before = 0, updated_at = ?
		WHERE type = ? AND status = 'queued' AND priority < ? AND `+forTarget,
		j.Priority, now, j.Type, j.Priority, j.SongID, j.SongID, j.CatalogID, j.CatalogID); err != nil {
		return Job{}, err
	}
	existing, ok, err := activeJob(ctx, tx, j.Type, j.SongID, j.CatalogID)
	if err != nil {
		return Job{}, err
	}
	if ok {
		return existing, tx.Commit()
	}
	if j.ID == "" {
		var b [8]byte
		_, _ = rand.Read(b[:]) // never fails: it crashes the program instead
		j.ID = prefix + "-" + hex.EncodeToString(b[:])
	}
	j.Status, j.Error, j.CreatedAt, j.UpdatedAt, j.Attempts, j.NotBefore, j.StartedAt, j.Stops = JobQueued, "", now, now, 0, 0, 0, 0
	if _, err := tx.ExecContext(ctx, `INSERT INTO jobs (`+jobColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.Type, j.Status, j.SongID, j.CatalogID, j.Error, j.Priority, j.CreatedAt, j.UpdatedAt, j.Attempts, j.NotBefore, j.StartedAt, j.Stops, j.AlignOnly); err != nil {
		return Job{}, err
	}
	return j, tx.Commit()
}

// NextJob claims the next queued job of a type that may run now (highest priority, then oldest)
// by marking it running, atomically: it counts the attempt, stamps started_at and clears the
// waiting message. ok is false when none is queued.
func NextJob(ctx context.Context, db *sql.DB, typ string) (j Job, ok bool, err error) {
	now := time.Now().UnixNano()
	return oneJob(db.QueryRowContext(ctx, `UPDATE jobs SET status = 'running', error = '', attempts = attempts + 1, started_at = ?1, updated_at = ?1
		WHERE id = (SELECT id FROM jobs WHERE type = ?2 AND status = 'queued' AND not_before <= ?1
			ORDER BY priority DESC, created_at, rowid LIMIT 1)
		RETURNING `+jobColumns, now, typ))
}

// Requeue puts a running job back in the queue to run again no sooner than notBefore, with msg
// saying why it waits; stopped counts it as a stop (Job.Stops), e.g. its worker was killed. It
// returns sql.ErrNoRows when no running job has the id, e.g. one that was cancelled meanwhile.
func Requeue(ctx context.Context, db *sql.DB, id string, notBefore time.Time, msg string, stopped bool) error {
	var at int64
	if !notBefore.IsZero() { // the zero Time has no unix nanoseconds
		at = notBefore.UnixNano()
	}
	return oneRow(db.ExecContext(ctx, `UPDATE jobs SET status = 'queued', not_before = ?, error = ?, stops = stops + ?, updated_at = ?
		WHERE id = ? AND status = 'running'`, at, msg, stopped, time.Now().UnixNano(), id)) // true binds as 1
}

// Release puts a running job back in the queue without counting its claim, with msg saying why it
// waits: its runner set it aside through no fault of the job, e.g. Encore is quitting. It returns
// sql.ErrNoRows when no running job has the id.
func Release(ctx context.Context, db *sql.DB, id, msg string) error {
	return oneRow(db.ExecContext(ctx, `UPDATE jobs SET status = 'queued', attempts = MAX(attempts - 1, 0), error = ?, updated_at = ?
		WHERE id = ? AND status = 'running'`, msg, time.Now().UnixNano(), id))
}

// SetAlignOnly records whether a job only aligns its song's lyrics again, as its runner decided
// when it claimed it.
func SetAlignOnly(ctx context.Context, db *sql.DB, id string, alignOnly bool) error {
	_, err := db.ExecContext(ctx, `UPDATE jobs SET align_only = ? WHERE id = ?`, alignOnly, id)
	return err
}

// oneRow turns an update that changed no row into sql.ErrNoRows.
func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, sql.ErrNoRows)
	}
	return nil
}

// CancelJob marks a queued or running job cancelled and returns it. It returns sql.ErrNoRows
// for an unknown job and ErrFinished for one that already ended. It does not stop a running
// job's work: the caller tells the job's runner to.
func CancelJob(ctx context.Context, db *sql.DB, id string) (Job, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer func() { _ = tx.Rollback() }()
	j, ok, err := oneJob(tx.QueryRowContext(ctx, `UPDATE jobs SET status = 'cancelled', updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running') RETURNING `+jobColumns, time.Now().UnixNano(), id))
	if err != nil {
		return Job{}, err
	}
	if !ok {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE id = ?)`, id).Scan(&exists); err != nil || !exists {
			return Job{}, cmp.Or(err, sql.ErrNoRows)
		}
		return Job{}, ErrFinished
	}
	return j, tx.Commit()
}

// CancelJobs marks queued and running jobs cancelled and returns them: every one when
// catalogIDs is nil, else the downloads of those catalog entries and the ai_upgrade jobs of
// their linked songs. Like CancelJob, it leaves stopping running work to the caller.
func CancelJobs(ctx context.Context, db *sql.DB, catalogIDs []string) ([]Job, error) {
	ids, err := json.Marshal(catalogIDs)
	if err != nil {
		return nil, err
	}
	return queryJobs(ctx, db, `UPDATE jobs SET status = 'cancelled', updated_at = ?1
		WHERE status IN ('queued', 'running') AND (?2
			OR catalog_id IN (SELECT value FROM json_each(?3))
			OR (type = 'ai_upgrade' AND song_id IN (SELECT song_id FROM catalog WHERE song_id != '' AND id IN (SELECT value FROM json_each(?3)))))
		RETURNING `+jobColumns, time.Now().UnixNano(), catalogIDs == nil, string(ids))
}

// RetryFailed queues every failed job of the given types again, with its attempts, stops, wait
// and error cleared, and returns them. A failed job that a newer job of its type and song or
// catalog entry superseded stays failed, so a retry never runs the same work twice.
func RetryFailed(ctx context.Context, db *sql.DB, types ...string) ([]Job, error) {
	return queryJobs(ctx, db, `UPDATE jobs SET status = 'queued', attempts = 0, stops = 0, not_before = 0, error = '', updated_at = ?
		WHERE status = 'failed' AND `+ofTypes+` AND `+newest+`
		RETURNING `+jobColumns, time.Now().UnixNano(), typeList(types))
}

// HasActiveJobs reports whether any job of the given types is queued (waiting included) or
// running. Pass the types something runs: a queued job nothing runs would keep it true forever.
func HasActiveJobs(ctx context.Context, db *sql.DB, types ...string) (bool, error) {
	var active bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE status IN ('queued', 'running') AND `+ofTypes+`)`,
		typeList(types)).Scan(&active)
	return active, err
}

// FinishJob marks a job done or failed with an error message and, when songID != "", its song.
// It returns sql.ErrNoRows for an unknown job, and for a cancelled one, which stays cancelled
// when its runner ends it meanwhile.
func FinishJob(ctx context.Context, db *sql.DB, id, status, errMsg, songID string) error {
	if status != JobDone && status != JobFailed {
		return fmt.Errorf("index: a job cannot finish as %q", status)
	}
	return oneRow(db.ExecContext(ctx, `UPDATE jobs SET status = ?, error = ?, song_id = CASE WHEN ? != '' THEN ? ELSE song_id END, updated_at = ?
		WHERE id = ? AND status != 'cancelled'`, status, errMsg, songID, songID, time.Now().UnixNano(), id))
}

// ListJobs returns every queued and running job, every failed one RetryFailed would queue again,
// and the limit most recent of the rest, newest first: the queue runs oldest first, so a list of
// only the newest would leave out the running job of a long queue.
func ListJobs(ctx context.Context, db *sql.DB, limit int) ([]Job, error) {
	return queryJobs(ctx, db, `SELECT `+jobColumns+` FROM jobs
		WHERE status IN ('queued', 'running') OR (status = 'failed' AND `+newest+`)
			OR rowid IN (SELECT rowid FROM jobs ORDER BY created_at DESC, rowid DESC LIMIT ?)
		ORDER BY created_at DESC, rowid DESC`, limit)
}

// queryJobs runs a query that yields job rows; it returns an empty list, not nil, for none.
func queryJobs(ctx context.Context, db *sql.DB, query string, args ...any) ([]Job, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	jobs := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// ActiveJob returns the queued or running job of a type for a song or catalog entry, if any.
func ActiveJob(ctx context.Context, db *sql.DB, typ, songID, catalogID string) (Job, bool, error) {
	return activeJob(ctx, db, typ, songID, catalogID)
}

// LatestJob returns the newest job of a type for a song or catalog entry, if any.
func LatestJob(ctx context.Context, db *sql.DB, typ, songID, catalogID string) (Job, bool, error) {
	return oneJob(db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs WHERE type = ? AND `+forTarget+`
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, typ, songID, songID, catalogID, catalogID))
}

// RequeueRunning puts jobs left running by a crash back in the queue, counting the stop, except
// one Encore stopped during maxStops times, which fails; call it once at startup, before any
// runner claims a job, or it requeues jobs that are really running. Runners Release their job
// when they stop cleanly, so a quit does not count.
func RequeueRunning(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `UPDATE jobs SET updated_at = ?1, stops = stops + 1,
		status = CASE WHEN stops + 1 >= ?2 THEN 'failed' ELSE 'queued' END,
		error = CASE WHEN stops + 1 >= ?2 THEN 'Encore stopped during this job three times; it was not tried again.' ELSE error END
		WHERE status = 'running'`, time.Now().UnixNano(), maxStops)
	return err
}

// rowQuerier is a *sql.DB or *sql.Tx.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func activeJob(ctx context.Context, q rowQuerier, typ, songID, catalogID string) (Job, bool, error) {
	return oneJob(q.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs
		WHERE type = ? AND status IN ('queued', 'running') AND `+forTarget+` ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		typ, songID, songID, catalogID, catalogID))
}

// oneJob scans a single-job query; ok is false when it found none.
func oneJob(row *sql.Row) (Job, bool, error) {
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	return j, err == nil, err
}

func scanJob(row interface{ Scan(dest ...any) error }) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Type, &j.Status, &j.SongID, &j.CatalogID, &j.Error, &j.Priority, &j.CreatedAt, &j.UpdatedAt,
		&j.Attempts, &j.NotBefore, &j.StartedAt, &j.Stops, &j.AlignOnly)
	return j, err
}
