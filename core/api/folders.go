package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/encore-karaoke/encore/core/library"
)

// folderRoutes serves the music folders the library scans: listing, adding and removing them,
// and browsing the folders of the machine Encore runs on to pick one (host only under the PIN,
// see hostReads).
func folderRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/library/folders", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Folders []library.Folder `json:"folders"`
		}{Folders: []library.Folder{}}
		if opts.Folders != nil {
			list, err := opts.Folders.List(r.Context())
			if err != nil {
				serverError(w, err)
				return
			}
			body.Folders = list
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	})

	mux.HandleFunc("POST /api/v1/library/folders", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.Path == "" {
			problem(w, http.StatusBadRequest, `Send {"path": <the folder's full path>}.`)
			return
		}
		if opts.Folders == nil {
			problem(w, http.StatusNotFound, "This server has no music library.")
			return
		}
		folder, err := opts.Folders.Add(r.Context(), body.Path)
		if folderError(w, err) {
			return
		}
		writeJSON(w, http.StatusCreated, "application/json", folder)
	})

	mux.HandleFunc("DELETE /api/v1/library/folders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if opts.Folders == nil {
			problem(w, http.StatusNotFound, "This server has no music library.")
			return
		}
		if folderError(w, opts.Folders.Remove(r.Context(), r.PathValue("id"))) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/v1/library/browse", func(w http.ResponseWriter, r *http.Request) {
		listing, err := library.Browse(r.URL.Query().Get("path"))
		if folderError(w, err) {
			return
		}
		writeJSON(w, http.StatusOK, "application/json", listing)
	})
}

// folderError answers a failed folder request, reporting whether there was one to answer.
func folderError(w http.ResponseWriter, err error) bool {
	var why library.FolderError
	switch {
	case err == nil:
		return false
	case errors.As(err, &why):
		problem(w, http.StatusBadRequest, why.Error())
	case errors.Is(err, library.ErrNoFolder):
		problem(w, http.StatusNotFound, "No such music folder.")
	case errors.Is(err, library.ErrFolderPinned):
		problem(w, http.StatusConflict, "This folder is set when Encore starts (-library-dir or ENCORE_LIBRARY_DIR), so it can't be removed here.")
	default:
		serverError(w, err)
	}
	return true
}
