package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// maxLyricOffsetMs bounds a lyric nudge: a different intro moves lyrics by seconds, not minutes.
const maxLyricOffsetMs = 60_000

// songRoutes serves search, manifests, lyrics and audio for the library.
func songRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("GET /api/v1/songs/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			limit = 50
		}
		results := struct {
			Songs   []json.RawMessage `json:"songs"`
			Offline []string          `json:"offline"` // the songs' ids whose drive is not connected
		}{Songs: []json.RawMessage{}, Offline: []string{}}
		if opts.Songs != nil {
			duet, _ := strconv.ParseBool(q.Get("duet"))
			filter := index.Filter{Genre: q.Get("genre"), Decade: q.Get("decade"), Duet: duet}
			manifests, err := index.SearchSongs(r.Context(), opts.Songs, q.Get("q"), filter, limit)
			if err != nil {
				serverError(w, err)
				return
			}
			off, err := offlineSongs(r.Context(), opts)
			if err != nil {
				serverError(w, err)
				return
			}
			for _, m := range manifests {
				results.Songs = append(results.Songs, m)
				var song struct{ ID string }
				if len(off) > 0 && json.Unmarshal(m, &song) == nil && off[song.ID] {
					results.Offline = append(results.Offline, song.ID)
				}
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
		text, err := songText(s)
		if err != nil {
			serverError(w, err)
			return
		}
		if doc := lyrics.Parse(text, m.DurationMs); doc != nil {
			writeJSON(w, http.StatusOK, "application/json", doc)
			return
		}
		findLyrics(w, r, opts, m.Title, m.Artist, m.DurationMs)
	})

	mux.HandleFunc("GET /api/v1/songs/{id}/pitch", func(w http.ResponseWriter, r *http.Request) {
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		text, err := songText(s)
		if err != nil {
			serverError(w, err)
			return
		}
		// shortcut: only UltraStar songs have notes; serve bundles' pitch maps once ksong extracts
		// them.
		if _, _, pitch := lyrics.ParseUltraStar(text); lyrics.IsUltraStar(text) && pitch != nil {
			writeJSON(w, http.StatusOK, "application/json", pitch)
			return
		}
		problem(w, http.StatusNotFound, "This song has no notes to score against.")
	})

	mux.HandleFunc("PATCH /api/v1/songs/{id}/offset", func(w http.ResponseWriter, r *http.Request) {
		offset, ok := readOffset(w, r)
		if !ok {
			return
		}
		if opts.Songs == nil {
			problem(w, http.StatusNotFound, "This server has no music library.")
			return
		}
		manifest, err := library.SetLyricOffset(r.Context(), opts.Songs, r.PathValue("id"), *offset)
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
		s, ok := song(w, r, opts)
		if !ok {
			return
		}
		if off, err := onUnpluggedDrive(r.Context(), opts, s.Path); err != nil || off {
			if err != nil {
				serverError(w, err)
			} else {
				problem(w, http.StatusConflict, "This song's drive is not connected.")
			}
			return
		}
		var m library.Manifest
		if err := json.Unmarshal(s.Manifest, &m); err != nil {
			serverError(w, err)
			return
		}
		asset := r.PathValue("asset")
		if library.IsBundle(s.Path) {
			streamBundle(w, r, opts, s.Path, m, asset)
			return
		}
		mime, video, _ := library.MediaType(s.Path)
		graphics, cdg := m.Assets["video"]
		cdg = cdg && graphics.MimeType == library.CDGType
		switch {
		case asset == "cover":
			streamCover(w, r, opts, s.Path)
		case asset != "base" && asset != "video":
			problem(w, http.StatusNotFound, "Songs from loose files have only base audio, a cover and, for videos, the video.")
		case asset == "video" && cdg: // beside the audio, named by the scan
			serveFile(w, r, filepath.Join(filepath.Dir(s.Path), graphics.Path), graphics.MimeType)
		case asset == "video" && !video:
			problem(w, http.StatusNotFound, "This song has no video.")
		case asset == "video" || !video:
			serveFile(w, r, s.Path, mime)
		default: // the audio of a video song
			streamVideoAudio(w, r, opts, s.Path, m.Assets["video"].SHA256)
		}
	})
}

// offlineSongs returns the ids of the songs whose music folder is not connected now, such as
// an unplugged drive's.
func offlineSongs(ctx context.Context, opts Options) (map[string]bool, error) {
	if opts.Folders == nil || opts.Songs == nil {
		return nil, nil
	}
	dirs, err := opts.Folders.Unreachable(ctx)
	if err != nil {
		return nil, err
	}
	off := map[string]bool{}
	for _, d := range dirs {
		ids, err := index.SongIDsUnder(ctx, opts.Songs, d)
		if err != nil {
			return nil, err
		}
		maps.Copy(off, ids)
	}
	return off, nil
}

// onUnpluggedDrive reports whether the song at path is in a music folder that is not connected.
func onUnpluggedDrive(ctx context.Context, opts Options, path string) (bool, error) {
	if opts.Folders == nil {
		return false, nil
	}
	dirs, err := opts.Folders.Unreachable(ctx)
	return index.UnderAny(path, dirs), err
}

// streamBundle serves one asset of a .ksong bundle; "base" is its baseAudio, or the audio of its
// video when it has none.
func streamBundle(w http.ResponseWriter, r *http.Request, opts Options, bundle string, m library.Manifest, asset string) {
	role := asset
	if asset == "base" {
		role = "baseAudio"
	}
	a, ok := m.Assets[role]
	if !ok {
		// The hash names the cached audio: it must be one, not a path.
		if v, isVideo := m.Assets["video"]; asset == "base" && isVideo && filepath.IsLocal(v.Path) && sha256Hex.MatchString(v.SHA256) {
			if info, err := os.Stat(bundle); err == nil && info.IsDir() { // ffmpeg reads files, not zip entries
				streamVideoAudio(w, r, opts, filepath.Join(bundle, v.Path), v.SHA256)
				return
			}
		}
		problem(w, http.StatusNotFound, "This song has no "+asset+".")
		return
	}
	f, err := library.OpenAsset(bundle, a.Path)
	if err != nil {
		slog.Warn("bundle asset", "bundle", bundle, "path", a.Path, "err", err)
		problem(w, http.StatusNotFound, "This song's "+asset+" is missing from its bundle.")
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", a.MimeType)
	http.ServeContent(w, r, "", time.Time{}, f)
}

// streamCover serves a loose song's cover, made on first use.
func streamCover(w http.ResponseWriter, r *http.Request, opts Options, path string) {
	err := fs.ErrNotExist
	if opts.CacheDir != "" {
		var cover string
		if cover, err = library.Cover(r.Context(), path, opts.CacheDir); err == nil {
			serveFile(w, r, cover, "image/jpeg")
			return
		}
	}
	if !errors.Is(err, fs.ErrNotExist) && r.Context().Err() == nil {
		slog.Warn("cover", "path", path, "err", err)
	}
	problem(w, http.StatusNotFound, "This song has no cover.")
}

// streamVideoAudio serves the audio track of a video file, taken out on first use.
func streamVideoAudio(w http.ResponseWriter, r *http.Request, opts Options, video, sha256 string) {
	if opts.CacheDir == "" {
		problem(w, http.StatusNotFound, "This server keeps no audio for video songs.")
		return
	}
	// Named by content hash: an edited video gets fresh audio.
	dst := filepath.Join(opts.CacheDir, sha256+".m4a")
	if err := library.ExtractAudio(r.Context(), video, dst); err != nil {
		slog.Warn("extract audio", "path", video, "err", err)
		problem(w, http.StatusBadGateway, "Could not take the audio out of this video.")
		return
	}
	serveFile(w, r, dst, "audio/mp4")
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

// errNoAnswer marks lookups that failed at LRCLIB rather than in the index.
var errNoAnswer = errors.New("LRCLIB did not answer")

// songText returns a library song's lyrics text: its sidecar, read again so edits show without a
// rescan, else what the scan found in the file's tags.
func songText(s index.Song) (string, error) {
	sidecar, ok := library.Sidecar(s.Path)
	if !ok {
		return s.Lyrics, nil
	}
	b, err := os.ReadFile(sidecar) //nolint:gosec // next to an indexed library file
	return string(b), err
}

// lookupLyrics returns LRCLIB's lyrics for a song, "" when it has none. Answers are kept in the
// index so each song is looked up once (and its lyrics work offline afterwards).
func lookupLyrics(ctx context.Context, opts Options, title, artist string, durationMs int64) (string, error) {
	key := fmt.Sprint(title, "\x00", artist, "\x00", durationMs)
	if opts.Songs != nil {
		if text, cached, err := index.CachedLyrics(ctx, opts.Songs, key); err != nil || cached {
			return text, err
		}
	}
	text, err := opts.Lyrics.Find(ctx, title, artist, durationMs)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	if opts.Songs != nil {
		if err := index.CacheLyrics(ctx, opts.Songs, key, text); err != nil {
			slog.Warn("lyrics cache", "err", err)
		}
	}
	return text, nil
}

// findLyrics answers with LRCLIB's lyrics for a song.
func findLyrics(w http.ResponseWriter, r *http.Request, opts Options, title, artist string, durationMs int64) {
	if opts.Lyrics == nil {
		problem(w, http.StatusNotFound, "No synced lyrics for this song.")
		return
	}
	text, err := lookupLyrics(r.Context(), opts, title, artist, durationMs)
	if errors.Is(err, errNoAnswer) {
		slog.Warn("lrclib", "title", title, "err", err)
		problem(w, http.StatusBadGateway, "LRCLIB did not answer.")
		return
	}
	if err != nil {
		serverError(w, err)
		return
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
	f, modTime, err := library.Open(path) // paths come from the index or the audio cache, never the request
	if err != nil {
		serverError(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, "", modTime, f)
}

func serverError(w http.ResponseWriter, err error) {
	slog.Error("api", "err", err)
	problem(w, http.StatusInternalServerError, "")
}
