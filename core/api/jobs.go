package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/index"
)

func toJobJSON(j index.Job) Job {
	job := Job{
		ID: j.ID, Type: j.Type, Status: j.Status, SongID: j.SongID, CatalogID: j.CatalogID, Error: j.Error,
		CreatedAt: unixTime(j.CreatedAt), StartedAt: unixTime(j.StartedAt), Attempts: j.Attempts, Resync: j.AlignOnly,
	}
	if j.Status == index.JobDone || j.Status == index.JobFailed || j.Status == index.JobCancelled {
		job.FinishedAt = unixTime(j.UpdatedAt)
	}
	return job
}

// unixTime is a job's unix-nanosecond time, or the zero Time for 0 (never).
func unixTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}

// jobList is the body of a JobList (openapi.yaml#/components/schemas/JobList).
type jobList struct {
	Jobs []Job `json:"jobs"`
}

func toJobList(jobs []index.Job) jobList {
	list := jobList{Jobs: []Job{}}
	for _, j := range jobs {
		list.Jobs = append(list.Jobs, toJobJSON(j))
	}
	return list
}

// jobTypes are the job types this server runs: without the AI worker, ai_upgrade jobs wait for a
// run that has it, so they are neither shown nor retried.
func jobTypes(opts Options) []string {
	if opts.AI == nil {
		return []string{index.JobDownload}
	}
	return []string{index.JobDownload, index.JobUpgrade}
}

// jobRoutes serves the persisted download and AI job queue: GET /jobs, cancelling and retrying
// jobs, and upgrade-now.
func jobRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var jobs []index.Job
		if opts.Songs != nil {
			var err error
			if jobs, err = index.ListJobs(r.Context(), opts.Songs, 100); err != nil {
				serverError(w, err)
				return
			}
			jobs = slices.DeleteFunc(jobs, func(j index.Job) bool { return !slices.Contains(jobTypes(opts), j.Type) })
		}
		writeJSON(w, http.StatusOK, "application/json", toJobList(jobs))
	})

	mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		err := sql.ErrNoRows
		var j index.Job
		if opts.Songs != nil {
			j, err = index.CancelJob(r.Context(), opts.Songs, r.PathValue("id"))
		}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			problem(w, http.StatusNotFound, "No job has this id.")
		case errors.Is(err, index.ErrFinished):
			problem(w, http.StatusConflict, "This job already finished.")
		case err != nil:
			serverError(w, err)
		default:
			stopJob(r.Context(), opts, j)
			writeJSON(w, http.StatusOK, "application/json", toJobJSON(j))
		}
	})

	mux.HandleFunc("POST /api/v1/jobs/cancel", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Pack *string `json:"pack"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) || body.Pack != nil && *body.Pack == "" {
			problem(w, http.StatusBadRequest, `Send no body to stop every job, or {"pack": <a catalog pack id>}.`)
			return
		}
		var ids []string // nil cancels every job
		if body.Pack != nil {
			var err error
			if ids, err = packEntries(r.Context(), opts.Catalog, *body.Pack); fetchProblem(w, err, "No catalog pack has this id.") {
				return
			}
		}
		var jobs []index.Job
		if opts.Songs != nil {
			var err error
			if jobs, err = index.CancelJobs(r.Context(), opts.Songs, ids); err != nil {
				serverError(w, err)
				return
			}
		}
		for _, j := range jobs {
			stopJob(r.Context(), opts, j)
		}
		writeJSON(w, http.StatusOK, "application/json", toJobList(jobs))
	})

	mux.HandleFunc("POST /api/v1/jobs/retry-failed", func(w http.ResponseWriter, r *http.Request) {
		var jobs []index.Job
		if opts.Songs != nil {
			var err error
			if jobs, err = index.RetryFailed(r.Context(), opts.Songs, jobTypes(opts)...); err != nil {
				serverError(w, err)
				return
			}
		}
		opts.AI.Wake() // nil-safe
		if opts.Catalog != nil {
			opts.Catalog.Wake()
		}
		writeJSON(w, http.StatusOK, "application/json", toJobList(jobs))
	})

	mux.HandleFunc("POST /api/v1/jobs/ai/{id}/upgrade-now", func(w http.ResponseWriter, r *http.Request) {
		if opts.AI == nil {
			problem(w, http.StatusServiceUnavailable, noWorker)
			return
		}
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		if !ai.Upgradable(s.Path) {
			problem(w, http.StatusConflict, "Only .ksong folder bundles can be upgraded.")
			return
		}
		job, err := opts.AI.Enqueue(r.Context(), s.ID, true)
		if err != nil {
			serverError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, "application/json", toJobJSON(job))
	})
}

// stopJob stops a cancelled job's work in case its loop is running it: the index only marks it. A
// cancelled download's picked upload goes too, so no later Get fetches it.
func stopJob(ctx context.Context, opts Options, j index.Job) {
	switch {
	case j.Type == index.JobUpgrade && opts.AI != nil:
		opts.AI.Cancel(j.ID)
	case j.Type == index.JobDownload && opts.Catalog != nil:
		opts.Catalog.Cancel(j.ID)
		if err := opts.Catalog.Unpick(ctx, j.CatalogID); err != nil {
			slog.Warn("catalog: dropping a cancelled pick", "entry", j.CatalogID, "err", err)
		}
	}
}
