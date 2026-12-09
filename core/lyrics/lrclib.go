package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// LRCLIB looks up synced lyrics on lrclib.net (plan §3.3).
type LRCLIB struct {
	BaseURL   string // https://lrclib.net
	UserAgent string // LRCLIB asks clients to name themselves
	Client    *http.Client
}

// NewLRCLIB returns a client for the public lrclib.net API.
func NewLRCLIB(version string) *LRCLIB {
	return &LRCLIB{
		BaseURL:   "https://lrclib.net",
		UserAgent: "Encore/" + version + " (self-hosted karaoke)",
		Client:    &http.Client{Timeout: 10 * time.Second},
	}
}

// maxDurationGapMs is how far a match's length may be from the song's before it counts as a
// different recording.
const maxDurationGapMs = 15000

// Find returns a song's lyrics: synced LRC, else plain text, or "" when LRCLIB has none. With an
// artist it searches title and artist fields; without one (an online video title) it runs a
// free-text search. durationMs, when known, picks the closest recording and rejects far-off ones.
// Callers cache answers (core/index): LRCLIB asks clients not to repeat lookups.
func (c *LRCLIB) Find(ctx context.Context, title, artist string, durationMs int64) (string, error) {
	q := url.Values{}
	if artist != "" {
		q.Set("track_name", title)
		q.Set("artist_name", artist)
	} else {
		q.Set("q", title)
	}
	results, err := c.search(ctx, q)
	if err != nil {
		return "", err
	}
	return pick(results, durationMs), nil
}

// Track is a song's synced lyrics on LRCLIB, with the length of the recording they were timed to.
type Track struct {
	SyncedLyrics string
	DurationMs   int64
	Album        string
}

// ErrNoSyncedLyrics means LRCLIB has no synced lyrics for a song.
var ErrNoSyncedLyrics = errors.New("lrclib: no synced lyrics")

// Synced returns the synced lyrics of a song's original recording: the best record of its most
// voted recording (see Clusters).
func (c *LRCLIB) Synced(ctx context.Context, title, artist string) (Track, error) {
	clusters, err := c.Clusters(ctx, title, artist)
	if err != nil {
		return Track{}, err
	}
	r := clusters[0].Records[0]
	return Track{SyncedLyrics: r.Synced, DurationMs: r.DurationMs, Album: r.Album}, nil
}

// search runs GET /api/search.
func (c *LRCLIB) search(ctx context.Context, q url.Values) ([]result, error) {
	var results []result
	return results, c.get(ctx, "/api/search?"+q.Encode(), &results)
}

// get decodes an LRCLIB answer into out. A 404 (no such record) is ErrNoSyncedLyrics.
func (c *LRCLIB) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	res, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return fmt.Errorf("lrclib: %s: %w", res.Status, ErrNoSyncedLyrics)
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("lrclib: %s", res.Status)
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("lrclib: %w", err)
	}
	return nil
}

type result struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	Duration     float64 `json:"duration"` // seconds
	SyncedLyrics string  `json:"syncedLyrics"`
	PlainLyrics  string  `json:"plainLyrics"`
	AlbumName    string  `json:"albumName"`
	Instrumental bool    `json:"instrumental"`
	HasWordSync  bool    `json:"hasWordSync"`
	Lyricsfile   string  `json:"lyricsfile"` // YAML, see ParseLyricsfile
}

// pick returns the lyrics closest in length to durationMs, synced ones before plain ones (in
// results order when the length is unknown), or "" when none is close enough.
func pick(results []result, durationMs int64) string {
	best, bestGap, bestSynced := "", int64(0), false
	for _, r := range results {
		text, synced := r.SyncedLyrics, true
		if strings.TrimSpace(text) == "" {
			text, synced = r.PlainLyrics, false
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		var gap int64
		if durationMs > 0 {
			gap = int64(r.Duration*1000) - durationMs
			gap = max(gap, -gap)
		}
		if gap > maxDurationGapMs {
			continue
		}
		if best == "" || synced && !bestSynced || synced == bestSynced && gap < bestGap {
			best, bestGap, bestSynced = text, gap, synced
		}
	}
	return best
}

var (
	bracketed = regexp.MustCompile(`\([^)]*\)|\[[^\]]*\]|【[^】]*】`)
	afterBar  = regexp.MustCompile(`\s*[|｜].*$`)
)

// CleanTitle strips what online video titles add around a song name ("(Official Video)",
// "[Lyrics]", "| Remastered") so the rest finds the song on LRCLIB.
func CleanTitle(title string) string {
	return strings.Join(strings.Fields(afterBar.ReplaceAllString(bracketed.ReplaceAllString(title, " "), "")), " ")
}
