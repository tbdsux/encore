package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/encore-karaoke/encore/core/index"
)

func toJobJSON(j index.Job) Job {
	job := Job{
		ID: j.ID, Type: j.Type, Status: j.Status, SongID: j.SongID, CatalogID: j.CatalogID, Error: j.Error,
		CreatedAt: unixTime(j.CreatedAt), StartedAt: unixTime(j.StartedAt), Attempts: j.Attempts,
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

// jobRoutes serves the persisted download queue: GET /jobs, cancelling and retrying jobs.
func jobRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var jobs []index.Job
		if opts.Songs != nil {
			var err error
			if jobs, err = index.ListJobs(r.Context(), opts.Songs, 100); err != nil {
				serverError(w, err)
				return
			}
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
			if jobs, err = index.RetryFailed(r.Context(), opts.Songs, index.JobDownload); err != nil {
				serverError(w, err)
				return
			}
		}
		if opts.Catalog != nil {
			opts.Catalog.Wake()
		}
		writeJSON(w, http.StatusOK, "application/json", toJobList(jobs))
	})
}

// stopJob stops a cancelled download in case the catalog's loop is running it: the index only
// marks it. Its picked upload goes too, so no later Get fetches it.
func stopJob(ctx context.Context, opts Options, j index.Job) {
	if opts.Catalog == nil {
		return
	}
	opts.Catalog.Cancel(j.ID)
	if err := opts.Catalog.Unpick(ctx, j.CatalogID); err != nil {
		slog.Warn("catalog: dropping a cancelled pick", "entry", j.CatalogID, "err", err)
	}
}
