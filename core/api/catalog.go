package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/sources"
)

// catalogRoutes serves the song catalog: its packs, its entries and fetching them.
func catalogRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/catalog/packs", func(w http.ResponseWriter, _ *http.Request) {
		body := struct {
			Packs []catalog.Pack `json:"packs"`
		}{Packs: []catalog.Pack{}}
		if opts.Catalog != nil {
			packs, err := opts.Catalog.Packs()
			if err != nil {
				serverError(w, err)
				return
			}
			body.Packs = packs
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	})

	mux.HandleFunc("GET /api/v1/catalog", func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		q := catalog.Query{Q: v.Get("q"), Pack: v.Get("pack"), Genre: v.Get("genre"), Decade: v.Get("decade"), Status: v.Get("status"), Limit: 200}
		if s := v.Get("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > 500 {
				problem(w, http.StatusBadRequest, "limit must be a whole number from 1 to 500.")
				return
			}
			q.Limit = n
		}
		if s := v.Get("duet"); s != "" {
			duet, err := strconv.ParseBool(s)
			if err != nil {
				problem(w, http.StatusBadRequest, "duet must be true or false.")
				return
			}
			q.Duet = duet
		}
		if q.Status != "" && !slices.Contains(catalog.Statuses, q.Status) {
			problem(w, http.StatusBadRequest, "status must be one of "+strings.Join(catalog.Statuses, ", ")+".")
			return
		}
		body := struct {
			Entries []catalog.Entry `json:"entries"`
		}{Entries: []catalog.Entry{}}
		if opts.Catalog != nil {
			entries, err := opts.Catalog.Search(r.Context(), q)
			if err != nil {
				serverError(w, err)
				return
			}
			body.Entries = entries
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	})

	mux.HandleFunc("GET /api/v1/catalog/more", func(w http.ResponseWriter, r *http.Request) {
		q, limit := strings.TrimSpace(r.URL.Query().Get("q")), 20
		if q == "" {
			problem(w, http.StatusBadRequest, "q must name a song.")
			return
		}
		if s := r.URL.Query().Get("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > 50 {
				problem(w, http.StatusBadRequest, "limit must be a whole number from 1 to 50.")
				return
			}
			limit = n
		}
		body := struct {
			Results []catalog.More `json:"results"`
		}{Results: []catalog.More{}}
		if opts.Catalog != nil {
			results, err := opts.Catalog.More(r.Context(), q, limit)
			if err != nil {
				slog.Warn("lrclib", "q", q, "err", err)
				problem(w, http.StatusServiceUnavailable, "Could not reach LRCLIB to look for more songs.")
				return
			}
			body.Results = append(body.Results, results...)
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	})

	mux.HandleFunc("POST /api/v1/catalog/entries", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			LrclibID string `json:"lrclibId"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.LrclibID == "" || strings.Trim(body.LrclibID, "0123456789") != "" {
			problem(w, http.StatusBadRequest, `Send {"lrclibId": <a /catalog/more result's lrclibId>}.`)
			return
		}
		var entry catalog.Entry
		created, err := false, catalog.ErrNotFound
		if opts.Catalog != nil {
			entry, created, err = opts.Catalog.AddUser(r.Context(), body.LrclibID)
		}
		if fetchProblem(w, err, "LRCLIB has no record with this id.") {
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, "application/json", entry)
	})

	mux.HandleFunc("POST /api/v1/catalog/{id}/fetch", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			VideoID *string `json:"videoId"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) || body.VideoID != nil && !sources.ValidID(*body.VideoID) {
			problem(w, http.StatusBadRequest, `Send no body, or {"videoId": <a YouTube video id>}.`)
			return
		}
		var j index.Job
		err := catalog.ErrNotFound
		switch {
		case opts.Catalog == nil:
		case body.VideoID != nil:
			j, err = opts.Catalog.EnqueueUpload(r.Context(), r.PathValue("id"), *body.VideoID)
		default:
			j, err = opts.Catalog.Enqueue(r.Context(), r.PathValue("id"))
		}
		if !fetchProblem(w, err, "No catalog song has this id.") {
			writeJSON(w, http.StatusAccepted, "application/json", toJobJSON(j))
		}
	})

	mux.HandleFunc("GET /api/v1/catalog/{id}/candidates", func(w http.ResponseWriter, r *http.Request) {
		results := []sources.Candidate{}
		err := catalog.ErrNotFound
		if opts.Catalog != nil {
			results, err = opts.Catalog.Candidates(r.Context(), r.PathValue("id"))
		}
		if errors.Is(err, catalog.ErrNoAnswer) {
			slog.Warn("catalog candidates", "err", err)
			problem(w, http.StatusServiceUnavailable, "Could not reach LRCLIB or YouTube to look for uploads of this song.")
			return
		}
		if !fetchProblem(w, err, "No catalog song has this id.") {
			writeJSON(w, http.StatusOK, "application/json", struct {
				Results []sources.Candidate `json:"results"`
			}{results})
		}
	})

	// titled serves a request that gives one of the user's packs a title, {"title": ...}, and
	// answers it with status.
	titled := func(status int, give func(c *catalog.Catalog, r *http.Request, title string) (catalog.Pack, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Title string `json:"title"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			dec.DisallowUnknownFields()
			err := dec.Decode(&body)
			title, ok := catalog.PackTitle(body.Title)
			if err != nil || !ok {
				problem(w, http.StatusBadRequest, `Send {"title": <1 to 60 characters>}.`)
				return
			}
			if opts.Catalog == nil {
				problem(w, http.StatusServiceUnavailable, "This server has no catalog.")
				return
			}
			p, err := give(opts.Catalog, r, title)
			if !packProblem(w, err) {
				writeJSON(w, status, "application/json", p)
			}
		}
	}
	mux.HandleFunc("POST /api/v1/catalog/packs", titled(http.StatusCreated, func(c *catalog.Catalog, r *http.Request, title string) (catalog.Pack, error) {
		return c.CreatePack(r.Context(), title)
	}))
	mux.HandleFunc("PATCH /api/v1/catalog/packs/{pack}", titled(http.StatusOK, func(c *catalog.Catalog, r *http.Request, title string) (catalog.Pack, error) {
		return c.RenamePack(r.Context(), r.PathValue("pack"), title)
	}))

	mux.HandleFunc("POST /api/v1/catalog/packs/import", func(w http.ResponseWriter, r *http.Request) {
		file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPackFile))
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			problem(w, http.StatusRequestEntityTooLarge, "A pack file can be at most 1 MB.")
			return
		case err != nil:
			problem(w, http.StatusBadRequest, "Could not read the pack file.")
			return
		case opts.Catalog == nil:
			problem(w, http.StatusServiceUnavailable, "This server has no catalog.")
			return
		}
		p, err := opts.Catalog.ImportPack(r.Context(), file)
		if !packProblem(w, err) {
			writeJSON(w, http.StatusCreated, "application/json", p)
		}
	})

	mux.HandleFunc("GET /api/v1/catalog/packs/{pack}/export", func(w http.ResponseWriter, r *http.Request) {
		var doc catalog.PackFile
		err := catalog.ErrNotFound
		if opts.Catalog != nil {
			doc, err = opts.Catalog.ExportPack(r.Context(), r.PathValue("pack"))
		}
		if packProblem(w, err) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": doc.ID + ".json"}))
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ") // a file people read and edit
		_ = enc.Encode(doc)
	})

	// userPack serves a change to a song of one of the user's packs: 204 once done, 404 for another
	// pack or an unknown entry. Songs can be taken out of pack mine too, put only in packs they made.
	userPack := func(change func(c *catalog.Catalog, r *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := catalog.ErrNotFound
			if opts.Catalog != nil {
				err = change(opts.Catalog, r)
			}
			switch {
			case errors.Is(err, catalog.ErrNotFound):
				problem(w, http.StatusNotFound, "No pack you made has this id, or no catalog song has this id.")
			case err != nil:
				serverError(w, err)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	mux.HandleFunc("DELETE /api/v1/catalog/packs/{pack}", func(w http.ResponseWriter, r *http.Request) {
		err := catalog.ErrNotFound
		if opts.Catalog != nil {
			err = opts.Catalog.DeletePack(r.Context(), r.PathValue("pack"))
		}
		if !packProblem(w, err) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("PUT /api/v1/catalog/packs/{pack}/entries/{id}", userPack(func(c *catalog.Catalog, r *http.Request) error {
		return c.AddToPack(r.Context(), r.PathValue("pack"), r.PathValue("id"))
	}))
	mux.HandleFunc("DELETE /api/v1/catalog/packs/{pack}/entries/{id}", userPack(func(c *catalog.Catalog, r *http.Request) error {
		return c.RemoveFromPack(r.Context(), r.PathValue("pack"), r.PathValue("id"))
	}))

	mux.HandleFunc("POST /api/v1/catalog/packs/{pack}/fetch", func(w http.ResponseWriter, r *http.Request) {
		var jobs []index.Job
		err := catalog.ErrNotFound
		if opts.Catalog != nil {
			jobs, err = opts.Catalog.EnqueuePack(r.Context(), r.PathValue("pack"))
		}
		if fetchProblem(w, err, "No catalog pack has this id.") {
			return
		}
		writeJSON(w, http.StatusAccepted, "application/json", toJobList(jobs))
	})
}

// packEntries returns the ids of a pack's catalog entries, never nil (index.CancelJobs takes nil
// for every job), or catalog.ErrNotFound.
func packEntries(ctx context.Context, c *catalog.Catalog, pack string) ([]string, error) {
	if c == nil {
		return nil, catalog.ErrNotFound
	}
	packs, err := c.Packs()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(packs, func(p catalog.Pack) bool { return p.ID == pack })
	if i < 0 {
		return nil, catalog.ErrNotFound
	}
	entries, err := c.Search(ctx, catalog.Query{Pack: pack, Limit: packs[i].Count}) // Count is its songs, entries or more
	ids := []string{}
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	return ids, err
}

// maxPackFile is the largest pack file an import takes: 1 MB, some thousands of songs.
const maxPackFile = 1 << 20

// packProblem answers a change to one of the user's packs that failed, and reports whether one
// did.
func packProblem(w http.ResponseWriter, err error) bool {
	var bad catalog.BadPack
	switch {
	case err == nil:
		return false
	case errors.As(err, &bad):
		problem(w, http.StatusBadRequest, string(bad))
	case errors.Is(err, catalog.ErrNotFound):
		problem(w, http.StatusNotFound, "No pack of yours has this id.")
	case errors.Is(err, catalog.ErrExists):
		problem(w, http.StatusConflict, "You already have a pack with this title.")
	default:
		serverError(w, err)
	}
	return true
}

// fetchProblem answers a catalog fetch that could not be queued, and reports whether there was
// one.
func fetchProblem(w http.ResponseWriter, err error, notFoundDetail string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, catalog.ErrNotFound):
		problem(w, http.StatusNotFound, notFoundDetail)
	case errors.Is(err, catalog.ErrNoOnline):
		problem(w, http.StatusServiceUnavailable, "Getting online songs needs yt-dlp: install it with `brew install yt-dlp`.")
	case errors.Is(err, catalog.ErrNoLibrary):
		problem(w, http.StatusServiceUnavailable, "Choose a music folder first: catalog songs are saved into it.")
	case errors.Is(err, catalog.ErrNoAnswer):
		slog.Warn("lrclib", "err", err)
		problem(w, http.StatusServiceUnavailable, "Could not reach LRCLIB to add this song.")
	default:
		serverError(w, err)
	}
	return true
}
