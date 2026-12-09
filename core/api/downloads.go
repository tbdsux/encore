package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// Job is a download or AI job (openapi.yaml#/components/schemas/Job).
type Job struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	SongID    string `json:"songId,omitempty"`
	CatalogID string `json:"catalogId,omitempty"`
	Error     string `json:"error,omitempty"`
	// The zero Time (never) is left out.
	CreatedAt  time.Time `json:"createdAt,omitzero"`
	StartedAt  time.Time `json:"startedAt,omitzero"`
	FinishedAt time.Time `json:"finishedAt,omitzero"`
	Attempts   int       `json:"attempts"`
	// Existing marks Save Offline's answer for a track already in the library.
	Existing bool `json:"existing,omitempty"`
	// Resync marks an ai_upgrade that re-syncs the lyrics with the song's stems.
	Resync bool `json:"resync,omitempty"`
}

// downloadRoutes serves Save Offline: an online track saved into the music folder as a .ksong
// bundle, with its LRCLIB lyrics (plan §3.1, mode 3), then queued for the AI worker unless it has a
// video. A track already in the library answers with its song.
// shortcut: the request answers once the song is saved, a few seconds, so it skips the job queue
// (GET /jobs); and anyone on the LAN may save until party rooms bring the host's
// Allow Guest Downloads toggle (Phase 2).
func downloadRoutes(mux *http.ServeMux, opts Options) {
	mux.HandleFunc("POST /api/v1/downloads", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL          string `json:"url"`
			KaraokeVideo bool   `json:"karaokeVideo"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			problem(w, http.StatusBadRequest, `Send {"url": <an online search result's url>}.`)
			return
		}
		id, ok := sources.IDFromURL(body.URL)
		if !ok {
			problem(w, http.StatusBadRequest, "That is not the address of an online video.")
			return
		}
		dir := ""
		if opts.Library != nil {
			dir = opts.Library()
		}
		if !opts.Online.Available() {
			problem(w, http.StatusServiceUnavailable, "Saving online songs needs yt-dlp: install it with `brew install yt-dlp`.")
			return
		}
		if dir == "" || opts.Songs == nil {
			problem(w, http.StatusServiceUnavailable, "Choose a music folder first: saved songs go into it.")
			return
		}
		ctx := r.Context()
		if songID, err := index.SongBySource(ctx, opts.Songs, sources.WatchURL(id)); err == nil {
			writeJSON(w, http.StatusOK, "application/json", Job{ID: "download-" + id, Type: index.JobDownload, Status: index.JobDone, SongID: songID, Existing: true})
			return
		} else if !errors.Is(err, sql.ErrNoRows) {
			serverError(w, err)
			return
		}
		track, err := opts.Online.Info(ctx, id)
		if err != nil {
			slog.Warn("online info", "id", id, "err", err)
			problem(w, http.StatusBadGateway, "Could not look this track up.")
			return
		}
		if track.Duration <= 0 {
			problem(w, http.StatusBadRequest, "This video has no length: live streams can't be saved.")
			return
		}
		song := library.NewSong{Source: sources.WatchURL(id), DurationMs: int64(track.Duration * 1000)}
		song.Title, song.Artist = songName(track)
		if song.Audio, err = opts.Online.Audio(ctx, id); err != nil {
			slog.Warn("online audio", "id", id, "err", err)
			problem(w, http.StatusBadGateway, "Could not fetch this track's audio.")
			return
		}
		if body.KaraokeVideo {
			if song.Video, err = opts.Online.Video(ctx, id); err != nil {
				slog.Warn("online video", "id", id, "err", err)
				problem(w, http.StatusBadGateway, "Could not fetch this track's video.")
				return
			}
			song.BurnedLyrics = true
		}
		if opts.Lyrics != nil {
			// Saved without lyrics when LRCLIB is down: the library looks again when it plays.
			var record string
			song.Lyrics, record, err = recordLyrics(ctx, opts.Lyrics, song.Title, song.Artist, song.DurationMs)
			if err == nil && song.Lyrics == nil { // no recording of this length: LRCLIB's closest lyrics
				var text string
				text, err = lookupLyrics(ctx, opts, song.Title, song.Artist, song.DurationMs)
				song.Lyrics = lyrics.Parse(text, song.DurationMs)
			}
			if err != nil {
				slog.Warn("lrclib", "title", song.Title, "err", err)
			}
			song.LyricsSource = library.LyricsSource{Provider: "lrclib", ID: record} // left out without a record
		}
		path, err := library.SaveBundle(ctx, dir, song.Artist+" - "+song.Title+" ["+id+"]", song)
		if err != nil {
			serverError(w, err)
			return
		}
		songID, err := library.IndexBundle(ctx, opts.Songs, path)
		if err != nil {
			serverError(w, err)
			return
		}
		opts.Online.Forget(id) // the bundle has its own copy
		// A karaoke video shows its own lyrics, so it needs no stems or word sync. The bundle decides,
		// not the request: saving a song again keeps the bundle saved before, maybe split already.
		if opts.AI != nil {
			var m library.Manifest
			s, err := index.GetSong(ctx, opts.Songs, songID)
			if err == nil {
				err = json.Unmarshal(s.Manifest, &m)
			}
			if c := m.Capabilities; err == nil && !c.HasVideo && !c.HasThreeStems && !c.HasTwoStems {
				_, err = opts.AI.Enqueue(ctx, songID, false)
			}
			if err != nil {
				slog.Warn("ai upgrade", "song", songID, "err", err) // the song is saved; Upgrade Now can queue it later
			}
		}
		writeJSON(w, http.StatusAccepted, "application/json", Job{ID: "download-" + id, Type: "offline_download", Status: "done", SongID: songID})
	})
}

// recordLyrics returns the lyrics of the LRCLIB recording an upload of durationMs plays, and the
// record's id (pickRecord), or no lyrics when LRCLIB has none that long.
func recordLyrics(ctx context.Context, c *lyrics.LRCLIB, title, artist string, durationMs int64) (*lyrics.Lyrics, string, error) {
	clusters, err := c.Clusters(ctx, title, artist)
	if err != nil && !errors.Is(err, lyrics.ErrNoSyncedLyrics) {
		return nil, "", err
	}
	doc, id := pickRecord(clusters, durationMs)
	return doc, id, nil
}

// pickRecord takes the lyrics of the first cluster within 2 s of an upload's length, from the
// record that suits the upload (Cluster.For).
func pickRecord(clusters []lyrics.Cluster, durationMs int64) (*lyrics.Lyrics, string) {
	for _, cl := range clusters {
		if max(cl.DurationMs-durationMs, durationMs-cl.DurationMs) > 2000 || len(cl.Records) == 0 {
			continue
		}
		r, doc := cl.For(durationMs)
		return doc, r.ID
	}
	return nil, ""
}

// songName names the song in an online video: YouTube's own track and artist when it knows them,
// else the title read as "Artist - Title" without "(Official Video)" and the like, else the title
// and the channel.
func songName(t sources.Track) (title, artist string) {
	if t.Track != "" && t.Artist != "" {
		return t.Track, t.Artist
	}
	title = cmp.Or(lyrics.CleanTitle(t.Title), t.Title)
	if a, rest, ok := strings.Cut(title, " - "); ok && a != "" && rest != "" {
		return rest, a
	}
	return title, cmp.Or(strings.TrimSuffix(t.Channel, " - Topic"), "Unknown artist")
}
