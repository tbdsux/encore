package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// maxLyricOffsetMs bounds a lyric nudge: a different intro moves lyrics by seconds, not minutes.
const maxLyricOffsetMs = 60_000

// songRoutes serves search, manifests, lyrics and audio for the library and online sources.
func songRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/songs/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			limit = 50
		}
		results := struct {
			Songs  []json.RawMessage   `json:"songs"`
			Online []sources.Candidate `json:"online"`
		}{Songs: []json.RawMessage{}, Online: []sources.Candidate{}}

		if q.Get("scope") == "online" {
			text := strings.TrimSpace(q.Get("q"))
			if opts.Online == nil {
				problem(w, http.StatusServiceUnavailable, "Online search needs yt-dlp installed on the server.")
				return
			}
			if text == "" {
				problem(w, http.StatusBadRequest, "q is required for online search.")
				return
			}
			if q.Get("onlineMode") != "original" {
				text += " karaoke"
			}
			if results.Online, err = opts.Online.Search(r.Context(), text, min(limit, 20)); err != nil {
				slog.Warn("online search", "err", err)
				problem(w, http.StatusBadGateway, "Online search failed.")
				return
			}
		} else if opts.Songs != nil {
			manifests, err := index.SearchSongs(r.Context(), opts.Songs, q.Get("q"), index.Filter{}, limit)
			if err != nil {
				serverError(w, err)
				return
			}
			for _, m := range manifests {
				results.Songs = append(results.Songs, m)
			}
		}
		writeJSON(w, http.StatusOK, "application/json", results)
	})

	mux.HandleFunc("GET /api/v1/songs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if s, ok := song(w, r, opts); ok {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(s.Manifest) //nolint:gosec // our own manifest JSON, sent as application/json
		}
	})

	mux.HandleFunc("GET /api/v1/songs/{id}/lyrics", func(w http.ResponseWriter, r *http.Request) {
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		var m library.Manifest
		if err := json.Unmarshal(s.Manifest, &m); err != nil {
			serverError(w, err)
			return
		}
		// The sidecar is read again, so edits show without a rescan; else the lyrics the scan
		// found in the file's tags.
		text := s.Lyrics
		if sidecar, ok := library.Sidecar(s.Path); ok {
			b, err := os.ReadFile(sidecar) //nolint:gosec // next to an indexed library file
			if err != nil {
				serverError(w, err)
				return
			}
			text = string(b)
		}
		if doc := lyrics.Parse(text, m.DurationMs); doc != nil {
			writeJSON(w, http.StatusOK, "application/json", doc)
			return
		}
		findLyrics(w, r, opts, m.Title, m.Artist, m.DurationMs)
	})

	mux.HandleFunc("PATCH /api/v1/songs/{id}/offset", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			LyricOffsetMs *int64 `json:"lyricOffsetMs"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.LyricOffsetMs == nil {
			problem(w, http.StatusBadRequest, "Send {\"lyricOffsetMs\": <integer>}.")
			return
		}
		if ms := *body.LyricOffsetMs; ms < -maxLyricOffsetMs || ms > maxLyricOffsetMs {
			problem(w, http.StatusBadRequest, "lyricOffsetMs must be within a minute either way.")
			return
		}
		if opts.Songs == nil {
			problem(w, http.StatusNotFound, "This server has no music library.")
			return
		}
		manifest, err := index.SetLyricOffset(r.Context(), opts.Songs, r.PathValue("id"), *body.LyricOffsetMs)
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, http.StatusNotFound, "No such song.")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifest) //nolint:gosec // our own manifest JSON, sent as application/json
	})

	mux.HandleFunc("GET /api/v1/songs/{id}/stream/{asset}", func(w http.ResponseWriter, r *http.Request) {
		asset := r.PathValue("asset")
		if asset != "base" && asset != "video" {
			problem(w, http.StatusNotFound, "Library songs have only base audio and, for videos, the video.")
			return
		}
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		mime, video, _ := library.MediaType(s.Path)
		switch {
		case asset == "video" && !video:
			problem(w, http.StatusNotFound, "This song has no video.")
		case asset == "video" || !video:
			serveFile(w, r, s.Path, mime)
		default: // the audio of a video song
			var m library.Manifest
			if err := json.Unmarshal(s.Manifest, &m); err != nil {
				serverError(w, err)
				return
			}
			if opts.CacheDir == "" {
				problem(w, http.StatusNotFound, "This server keeps no audio for video songs.")
				return
			}
			// Named by content hash: an edited video gets fresh audio.
			dst := filepath.Join(opts.CacheDir, m.Assets["video"].SHA256+".m4a")
			if err := library.ExtractAudio(r.Context(), s.Path, dst); err != nil {
				slog.Warn("extract audio", "path", s.Path, "err", err)
				problem(w, http.StatusBadGateway, "Could not take the audio out of this video.")
				return
			}
			serveFile(w, r, dst, "audio/mp4")
		}
	})

	mux.HandleFunc("GET /api/v1/lyrics/search", func(w http.ResponseWriter, r *http.Request) {
		q := lyrics.CleanTitle(r.URL.Query().Get("q"))
		if q == "" {
			problem(w, http.StatusBadRequest, "q is required.")
			return
		}
		durationMs, _ := strconv.ParseInt(r.URL.Query().Get("durationMs"), 10, 64)
		findLyrics(w, r, opts, q, "", durationMs)
	})

	mux.HandleFunc("GET /api/v1/live/proxy/{streamToken}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("streamToken")
		if opts.Online == nil {
			problem(w, http.StatusServiceUnavailable, "Online playback needs yt-dlp installed on the server.")
			return
		}
		if !sources.ValidID(id) {
			problem(w, http.StatusNotFound, "Unknown stream.")
			return
		}
		path, err := opts.Online.Audio(r.Context(), id)
		if err != nil {
			slog.Warn("online audio", "id", id, "err", err)
			problem(w, http.StatusBadGateway, "Could not fetch this track's audio.")
			return
		}
		serveFile(w, r, path, "audio/mp4")
	})
}

// song looks up the {id} path value; when it answers false it has written the error.
func song(w http.ResponseWriter, r *http.Request, opts Options) (index.Song, bool) {
	if opts.Songs == nil {
		problem(w, http.StatusNotFound, "This server has no music library.")
		return index.Song{}, false
	}
	s, err := index.GetSong(r.Context(), opts.Songs, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		problem(w, http.StatusNotFound, "No such song.")
		return s, false
	}
	if err != nil {
		serverError(w, err)
		return s, false
	}
	return s, true
}

// findLyrics answers with LRCLIB's lyrics for a song, kept in the index so each song is looked
// up once (and the lyrics work offline afterwards).
func findLyrics(w http.ResponseWriter, r *http.Request, opts Options, title, artist string, durationMs int64) {
	if opts.Lyrics == nil {
		problem(w, http.StatusNotFound, "No synced lyrics for this song.")
		return
	}
	key := fmt.Sprint(title, "\x00", artist, "\x00", durationMs)
	text, cached := "", false
	if opts.Songs != nil {
		var err error
		if text, cached, err = index.CachedLyrics(r.Context(), opts.Songs, key); err != nil {
			serverError(w, err)
			return
		}
	}
	if !cached {
		var err error
		if text, err = opts.Lyrics.Find(r.Context(), title, artist, durationMs); err != nil {
			slog.Warn("lrclib", "title", title, "err", err)
			problem(w, http.StatusBadGateway, "LRCLIB did not answer.")
			return
		}
		if opts.Songs != nil {
			if err := index.CacheLyrics(r.Context(), opts.Songs, key, text); err != nil {
				slog.Warn("lyrics cache", "err", err)
			}
		}
	}
	doc := lyrics.Parse(text, durationMs)
	if doc == nil {
		problem(w, http.StatusNotFound, "No lyrics found for this song.")
		return
	}
	writeJSON(w, http.StatusOK, "application/json", doc)
}

// serveFile streams a file with byte-range support.
func serveFile(w http.ResponseWriter, r *http.Request, path, contentType string) {
	f, err := os.Open(path) //nolint:gosec // paths come from the index or the yt-dlp cache, never the request
	if err != nil {
		serverError(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func serverError(w http.ResponseWriter, err error) {
	slog.Error("api", "err", err)
	problem(w, http.StatusInternalServerError, "")
}
