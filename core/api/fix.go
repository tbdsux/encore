package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
)

// noWorker answers the routes that queue AI jobs on a server without the AI worker.
const noWorker = "Splitting songs into stems needs the AI worker: install it with `bun run worker:install`, then restart Encore."

// lyricsCandidate is an LRCLIB record of a library song (openapi.yaml#/components/schemas/LyricsCandidate).
type lyricsCandidate struct {
	LrclibID    string `json:"lrclibId"`
	Album       string `json:"album,omitempty"`
	DurationMs  int64  `json:"durationMs"`
	Lines       int    `json:"lines"`
	HasWordSync bool   `json:"hasWordSync"`
	Current     bool   `json:"current"`
}

// fixRoutes serves what fixes a song in the app: marking it reviewed, re-syncing its words,
// replacing its lyrics, and removing it.
func fixRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("POST /api/v1/songs/{id}/review", func(w http.ResponseWriter, r *http.Request) {
		s, ok := bundleSong(w, r, opts)
		if !ok {
			return
		}
		if _, err := library.UpdateManifest(r.Context(), opts.Songs, s.ID, map[string]any{"reviewed": true}); err != nil {
			songError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/v1/songs/{id}/resync", func(w http.ResponseWriter, r *http.Request) {
		offset, ok := readOffset(w, r, true)
		if !ok {
			return
		}
		if opts.AI == nil {
			problem(w, http.StatusServiceUnavailable, noWorker)
			return
		}
		s, ok := bundleSong(w, r, opts)
		if !ok || syncing(w, r, opts, s.ID) {
			return
		}
		if err := lineSource(s); err != nil {
			serverError(w, err)
			return
		}
		job, err := opts.AI.EnqueueResync(r.Context(), s.ID, offset)
		if err != nil {
			songError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, "application/json", toJobJSON(job))
	})

	mux.HandleFunc("GET /api/v1/songs/{id}/lyrics/candidates", func(w http.ResponseWriter, r *http.Request) {
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		var m library.Manifest
		if err := json.Unmarshal(s.Manifest, &m); err != nil {
			serverError(w, err)
			return
		}
		if opts.Lyrics == nil {
			problem(w, http.StatusServiceUnavailable, "This server does not look lyrics up on LRCLIB.")
			return
		}
		clusters, err := opts.Lyrics.Clusters(r.Context(), m.Title, m.Artist)
		if err != nil && !errors.Is(err, lyrics.ErrNoSyncedLyrics) {
			slog.Warn("lrclib", "title", m.Title, "err", err)
			problem(w, http.StatusServiceUnavailable, "Could not reach LRCLIB to look for other lyrics.")
			return
		}
		body := struct {
			Results []lyricsCandidate `json:"results"`
		}{Results: []lyricsCandidate{}}
		for _, cl := range clusters {
			for _, rec := range cl.Records {
				if max(rec.DurationMs-m.DurationMs, m.DurationMs-rec.DurationMs) > 2000 { // another recording
					continue
				}
				body.Results = append(body.Results, lyricsCandidate{
					LrclibID: rec.ID, Album: rec.Album, DurationMs: rec.DurationMs, Lines: rec.Lines, HasWordSync: rec.Words != nil,
					Current: m.Source.Lyrics != nil && m.Source.Lyrics.ID == rec.ID,
				})
			}
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	})

	mux.HandleFunc("PUT /api/v1/songs/{id}/lyrics", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			LrclibID *string `json:"lrclibId"`
			LRC      *string `json:"lrc"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || (body.LrclibID == nil) == (body.LRC == nil) ||
			body.LrclibID != nil && (*body.LrclibID == "" || strings.Trim(*body.LrclibID, "0123456789") != "") || body.LRC != nil && *body.LRC == "" {
			problem(w, http.StatusBadRequest, `Send {"lrclibId": <a lyrics candidate's lrclibId>} or {"lrc": <the text of an .lrc file>}.`)
			return
		}
		if opts.AI == nil {
			problem(w, http.StatusServiceUnavailable, noWorker)
			return
		}
		s, ok := bundleSong(w, r, opts)
		if !ok || syncing(w, r, opts, s.ID) {
			return
		}
		var m library.Manifest
		if err := json.Unmarshal(s.Manifest, &m); err != nil {
			serverError(w, err)
			return
		}
		var record *library.LyricsSource // none: the user's own .lrc comes from no record
		var doc *lyrics.Lyrics
		if body.LRC != nil {
			doc = lyrics.Parse(*body.LRC, m.DurationMs)
		} else {
			if opts.Lyrics == nil {
				problem(w, http.StatusServiceUnavailable, "This server does not look lyrics up on LRCLIB.")
				return
			}
			rec, err := opts.Lyrics.Record(r.Context(), *body.LrclibID)
			if errors.Is(err, lyrics.ErrNoSyncedLyrics) {
				problem(w, http.StatusNotFound, "LRCLIB has no synced lyrics with this id.")
				return
			}
			if err != nil {
				slog.Warn("lrclib", "id", *body.LrclibID, "err", err)
				problem(w, http.StatusServiceUnavailable, "Could not reach LRCLIB for these lyrics.")
				return
			}
			// Its LRC even when it has a word document: the aligner anchors on LRC stamps, and a word
			// document can merge lines (a real song aligned 34 of 35 lines from the LRC, 32 of 34 from that).
			doc = lyrics.ParseLRC(rec.Synced, m.DurationMs)
			record = &library.LyricsSource{Provider: "lrclib", ID: rec.ID}
		}
		if doc = lineTimed(doc); doc == nil {
			problem(w, http.StatusBadRequest, "These lyrics have no timed lines: send an .lrc file with [mm:ss.xx] stamps.")
			return
		}
		b, err := json.Marshal(doc)
		if err != nil {
			serverError(w, err)
			return
		}
		// The source word sync aligns from (library.LineLyrics), and what plays until it has.
		for _, name := range []string{library.LineLyrics, "lyrics.json"} {
			if err := library.ReplaceFile(filepath.Join(s.Path, name), b); err != nil {
				serverError(w, err)
				return
			}
		}
		sum := sha256.Sum256(b)
		asset, _ := json.Marshal(library.Asset{Path: "lyrics.json", MimeType: "application/json", SizeBytes: int64(len(b)), SHA256: hex.EncodeToString(sum[:])})
		recordJSON, _ := json.Marshal(record) // both marshal: plain structs
		// Only the fields the lyrics change, in the file as it is now: a job that ended during the
		// LRCLIB call has merged its stems since the index was read.
		if err := library.EditManifest(s.Path, func(m map[string]json.RawMessage) error {
			delete(m, "alignment")
			delete(m, "reviewed")
			return errors.Join(
				editObject(m, "assets", func(o map[string]json.RawMessage) { o["lyrics"] = asset }),
				editObject(m, "capabilities", func(o map[string]json.RawMessage) { o["hasWordSync"] = json.RawMessage("false") }),
				editObject(m, "source", func(o map[string]json.RawMessage) {
					delete(o, "lyrics")
					if record != nil {
						o["lyrics"] = recordJSON
					}
				}),
			)
		}); err != nil {
			serverError(w, err)
			return
		}
		if _, err := library.IndexBundle(r.Context(), opts.Songs, s.Path); err != nil {
			serverError(w, err)
			return
		}
		job, err := opts.AI.EnqueueResync(r.Context(), s.ID, nil)
		if err != nil {
			songError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, "application/json", toJobJSON(job))
	})

	mux.HandleFunc("DELETE /api/v1/songs/{id}", func(w http.ResponseWriter, r *http.Request) {
		s, ok := bundleSong(w, r, opts)
		if !ok {
			return
		}
		if opts.Catalog != nil { // a re-pick's download would bring the song back
			if err := opts.Catalog.CancelFetches(r.Context(), s.ID); err != nil {
				serverError(w, err)
				return
			}
		}
		if err := catalog.RemoveSong(r.Context(), opts.Songs, opts.AI, s.ID); err != nil {
			songError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// bundleSong looks up the {id} path value as song does, and answers 409 unless the song is a
// .ksong folder bundle, which the app can change; when it answers false it has written the error.
func bundleSong(w http.ResponseWriter, r *http.Request, opts Options) (index.Song, bool) {
	s, ok := song(w, r, opts)
	if ok && !library.IsFolderBundle(s.Path) {
		songError(w, library.ErrNotFolderBundle)
		return s, false
	}
	return s, ok
}

// syncing answers 409 when the song's AI job is running: its worker has read, or is about to
// read, the lyrics and nudge it aligns, and what it writes at the end would undo a change made
// now. When it answers true it has written the error.
func syncing(w http.ResponseWriter, r *http.Request, opts Options, songID string) bool {
	j, ok, err := index.ActiveJob(r.Context(), opts.Songs, index.JobUpgrade, songID, "")
	switch {
	case err != nil:
		serverError(w, err)
	case ok && j.Status == index.JobRunning:
		problem(w, http.StatusConflict, "This song is being split or synced right now: try again once that ends.")
	default:
		return false
	}
	return true
}

// lineSource gives a word-timed song without source lyrics (LRCLIB's own word timing) one, its
// lines' stamps and text, so a re-sync aligns it even when its job has to split it first.
func lineSource(s index.Song) error {
	path := filepath.Join(s.Path, library.LineLyrics)
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return err // nil: it has one
	}
	var doc lyrics.Lyrics
	var src *lyrics.Lyrics // none for plain lyrics, which have nothing to align from; the worker copies line-timed ones
	if json.Unmarshal([]byte(s.Lyrics), &doc) == nil && doc.TimingGranularity == "word" {
		src = lineTimed(&doc)
	}
	if src == nil {
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return library.ReplaceFile(path, b)
}

// editObject changes a top-level object field of a manifest in place; missing or null is empty.
func editObject(m map[string]json.RawMessage, field string, edit func(o map[string]json.RawMessage)) error {
	var o map[string]json.RawMessage
	if raw := m[field]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &o); err != nil {
			return err
		}
	}
	if o == nil {
		o = map[string]json.RawMessage{}
	}
	edit(o)
	m[field], _ = json.Marshal(o) // a map of parsed JSON always marshals
	return nil
}

// songError answers a failed change to a song: 404 when it left the library meanwhile, 409 when it
// is not a folder bundle.
func songError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		problem(w, http.StatusNotFound, "No such song.")
	case errors.Is(err, library.ErrNotFolderBundle):
		problem(w, http.StatusConflict, "Only .ksong folder bundles can be changed in Encore.")
	default:
		serverError(w, err)
	}
}

// readOffset reads a {"lyricOffsetMs"} body (openapi.yaml#/components/schemas/LyricOffsetUpdate);
// with optional, no body at all reads as nil. When it answers false it has written the error.
func readOffset(w http.ResponseWriter, r *http.Request, optional bool) (*int64, bool) {
	var body struct {
		LyricOffsetMs *int64 `json:"lyricOffsetMs"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	if optional && errors.Is(err, io.EOF) {
		return nil, true
	}
	if err != nil || body.LyricOffsetMs == nil {
		problem(w, http.StatusBadRequest, "Send {\"lyricOffsetMs\": <integer>}.")
		return nil, false
	}
	if ms := *body.LyricOffsetMs; ms < -maxLyricOffsetMs || ms > maxLyricOffsetMs {
		problem(w, http.StatusBadRequest, "lyricOffsetMs must be within a minute either way.")
		return nil, false
	}
	return body.LyricOffsetMs, true
}

// lineTimed returns lyrics as a line-timed source for word sync: each line's window and text,
// renumbered, without tokens. It returns nil for no lyrics, or when a line has no window or breaks
// lyrics.schema.json.
func lineTimed(doc *lyrics.Lyrics) *lyrics.Lyrics {
	if doc == nil || len(doc.Lines) == 0 {
		return nil
	}
	out := &lyrics.Lyrics{FormatVersion: 1, TimingGranularity: "line"}
	for i, l := range doc.Lines {
		if l.StartMs == nil || l.EndMs == nil || *l.StartMs < 0 || *l.EndMs < *l.StartMs ||
			!slices.Contains([]string{"A", "B", "both", "backing"}, l.Singer) || l.Lane != 0 && l.Lane != 1 {
			return nil
		}
		out.Lines = append(out.Lines, lyrics.Line{ID: "l" + strconv.Itoa(i+1), StartMs: l.StartMs, EndMs: l.EndMs, Singer: l.Singer, Lane: l.Lane, Text: l.Text})
	}
	return out
}
