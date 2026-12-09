package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Candidate is an unresolved online search result (openapi.yaml#/components/schemas/OnlineCandidate).
type Candidate struct {
	ID           string `json:"id"`
	URL          string `json:"url"`
	Title        string `json:"title"`
	Channel      string `json:"channel,omitempty"`
	DurationMs   int64  `json:"durationMs,omitempty"`
	ThumbnailURL string `json:"thumbnailUrl,omitempty"`
	// KaraokeVideo marks results of a karaoke search: videos that show their own lyrics.
	KaraokeVideo bool `json:"karaokeVideo,omitempty"`
}

// YtDlp searches and fetches online audio with the user-installed yt-dlp CLI (plan §3.1).
type YtDlp struct {
	cacheDir string

	mu        sync.Mutex
	locks     map[string]*sync.Mutex
	searches  map[string]search
	version   string
	versionAt time.Time
}

// search is a cached flat search.
type search struct {
	at    time.Time
	found []Candidate
}

// searchTTL is how long a search's results are reused: guests at one party search the same songs,
// and the external site should not see every keystroke of it (plan §3.5).
const searchTTL = 10 * time.Minute

// NewYtDlp returns the yt-dlp adapter; fetched audio is kept in cacheDir. yt-dlp itself is looked
// up on PATH by each call, so one installed after startup works without a restart.
func NewYtDlp(cacheDir string) *YtDlp {
	return &YtDlp{cacheDir: cacheDir, locks: map[string]*sync.Mutex{}, searches: map[string]search{}}
}

// bin is yt-dlp's path on PATH now.
func bin() (string, error) {
	path, err := exec.LookPath("yt-dlp")
	if err != nil {
		return "", fmt.Errorf("yt-dlp is not installed: %w", err)
	}
	return path, nil
}

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ValidID reports whether id is a YouTube video id, the only ids Search returns.
func ValidID(id string) bool { return videoID.MatchString(id) }

// WatchURL is the page of a YouTube video.
func WatchURL(id string) string { return "https://www.youtube.com/watch?v=" + id }

// IDFromURL returns the video id of a YouTube URL (watch?v= or youtu.be), as Candidate.URL holds.
func IDFromURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	id := u.Query().Get("v")
	if u.Host == "youtu.be" {
		id = strings.TrimPrefix(u.Path, "/")
	}
	return id, ValidID(id)
}

// Track is what an online video says about itself.
type Track struct {
	Title   string `json:"title"`
	Channel string `json:"channel"`
	// Track and Artist are set when YouTube knows the song in the video.
	Track    string  `json:"track"`
	Artist   string  `json:"artist"`
	Duration float64 `json:"duration"`
}

// Info fetches a video's details without downloading it.
func (y *YtDlp) Info(ctx context.Context, id string) (Track, error) {
	if !ValidID(id) {
		return Track{}, fmt.Errorf("not a video id: %q", id)
	}
	ytdlp, err := bin()
	if err != nil {
		return Track{}, err
	}
	out, err := exec.CommandContext(ctx, ytdlp, "--dump-json", "--skip-download", "--no-playlist", "--no-warnings", "--", WatchURL(id)).Output() //nolint:gosec // fixed binary, validated id
	if err != nil {
		return Track{}, fmt.Errorf("yt-dlp: %w", exitDetail(err))
	}
	var t Track
	if err := json.Unmarshal(out, &t); err != nil {
		return Track{}, fmt.Errorf("yt-dlp: %w", err)
	}
	return t, nil
}

// Search runs a flat YouTube search: titles and ids only, nothing resolved until a pick. Results
// are reused for searchTTL.
func (y *YtDlp) Search(ctx context.Context, q string, limit int) ([]Candidate, error) {
	key := strconv.Itoa(limit) + ":" + strings.ToLower(strings.Join(strings.Fields(q), " "))
	now := time.Now()
	y.mu.Lock()
	cached, ok := y.searches[key]
	y.mu.Unlock()
	if ok && now.Sub(cached.at) < searchTTL {
		return cached.found, nil
	}

	ytdlp, err := bin()
	if err != nil {
		return nil, err
	}
	args := []string{"--flat-playlist", "--dump-single-json", "--no-warnings", "--", "ytsearch" + strconv.Itoa(limit) + ":" + q}
	out, err := exec.CommandContext(ctx, ytdlp, args...).Output() //nolint:gosec // fixed binary, query is one argument after "--"
	if err != nil {
		return nil, fmt.Errorf("yt-dlp search: %w", exitDetail(err))
	}
	found, err := parseSearch(out)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(found, func(c Candidate) bool { return c.DurationMs > 0 }) {
		return found, nil // no lengths: an outdated yt-dlp, so an updated one gets to search again
	}
	y.mu.Lock()
	for k, s := range y.searches {
		if now.Sub(s.at) >= searchTTL {
			delete(y.searches, k) // expired ones go, so the cache stays one party's searches
		}
	}
	y.searches[key] = search{now, found}
	y.mu.Unlock()
	return found, nil
}

func parseSearch(out []byte) ([]Candidate, error) {
	var result struct {
		Entries []struct {
			ID         string  `json:"id"`
			Title      string  `json:"title"`
			Channel    string  `json:"channel"`
			Uploader   string  `json:"uploader"`
			Duration   float64 `json:"duration"`
			Thumbnails []struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, fmt.Errorf("yt-dlp search: %w", err)
	}
	found := []Candidate{}
	for _, e := range result.Entries {
		if !ValidID(e.ID) || e.Title == "" {
			continue
		}
		c := Candidate{ID: e.ID, URL: WatchURL(e.ID), Title: e.Title, Channel: e.Channel, DurationMs: int64(e.Duration * 1000)}
		if c.Channel == "" {
			c.Channel = e.Uploader
		}
		if n := len(e.Thumbnails); n > 0 {
			c.ThumbnailURL = e.Thumbnails[n-1].URL
		}
		found = append(found, c)
	}
	return found, nil
}

// Audio returns the path of the video's audio as an .m4a file, which every browser engine can
// decode, fetching it on first use. Forget it once it is copied into the library.
func (y *YtDlp) Audio(ctx context.Context, id string) (string, error) {
	// -x converts anything but m4a with ffmpeg.
	return y.fetch(ctx, id, ".m4a", "-f", "bestaudio[ext=m4a]/bestaudio", "-x", "--audio-format", "m4a")
}

// Video returns the path of the video's picture without sound, an .mp4 of at most 720p (H.264
// where offered, which every browser plays) to show muted beside Audio, fetching it on first use.
func (y *YtDlp) Video(ctx context.Context, id string) (string, error) {
	return y.fetch(ctx, id, ".mp4", "-f", "bv*[ext=mp4][vcodec^=avc1][height<=720]/bv*[ext=mp4][height<=720]/bv*[ext=mp4]")
}

// fetch downloads a video's media with the given format arguments into the cache as id+ext,
// unless it is there already. Concurrent calls for one file share one download.
func (y *YtDlp) fetch(ctx context.Context, id, ext string, format ...string) (string, error) {
	if !ValidID(id) {
		return "", fmt.Errorf("not a video id: %q", id)
	}
	path := filepath.Join(y.cacheDir, id+ext)
	lock := y.lock(path)
	lock.Lock()
	defer lock.Unlock()

	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	ytdlp, err := bin()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(y.cacheDir, 0o750); err != nil {
		return "", err
	}
	// yt-dlp writes the final name only when done.
	args := append([]string{"--no-playlist", "--quiet", "--no-warnings", "--no-progress"}, format...)
	args = append(args, "-o", filepath.Join(y.cacheDir, id+".%(ext)s"), "--", WatchURL(id))
	if _, err := exec.CommandContext(ctx, ytdlp, args...).Output(); err != nil { //nolint:gosec // fixed binary, validated id
		return "", fmt.Errorf("yt-dlp: %w", exitDetail(err))
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("yt-dlp wrote no %s: %w", ext, err)
	}
	return path, nil
}

// lock returns the lock of one cache file, held while fetch or Forget changes it.
func (y *YtDlp) lock(path string) *sync.Mutex {
	y.mu.Lock()
	defer y.mu.Unlock()
	lock, ok := y.locks[path]
	if !ok {
		lock = &sync.Mutex{}
		y.locks[path] = lock
	}
	return lock
}

// Forget removes a video's files from the cache (its audio, video and any partial download), as
// they are not needed once copied into the library. A download of them in progress ends first.
func (y *YtDlp) Forget(id string) {
	if !ValidID(id) {
		return
	}
	for _, ext := range []string{".m4a", ".mp4"} {
		lock := y.lock(filepath.Join(y.cacheDir, id+ext))
		lock.Lock()
		defer lock.Unlock()
	}
	entries, _ := os.ReadDir(y.cacheDir) // no cache: nothing to forget
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), id+".") { // ids are all 11 characters: never another id's file
			path := filepath.Join(y.cacheDir, e.Name())
			if err := os.Remove(path); err != nil {
				slog.Warn("yt-dlp cache: forgetting a file", "path", path, "err", err)
			}
		}
	}
}

// Sweep deletes the files directly in a cache folder that were neither written nor, where the
// system records it, read for maxAge. A missing folder has nothing to sweep.
func Sweep(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("cache sweep", "dir", dir, "err", err)
	}
	removed := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		used := info.ModTime()
		if read := accessed(info); read.After(used) {
			used = read
		}
		if time.Since(used) < maxAge {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if err := os.Remove(path); err != nil {
			slog.Warn("cache sweep", "path", path, "err", err)
			continue
		}
		removed++
	}
	if removed > 0 {
		slog.Info("cache swept", "dir", dir, "removed", removed)
	}
}

// exitDetail adds yt-dlp's error line to its exit error: the last stderr line that starts with
// "ERROR:", as some errors (a region block) end with lines of advice, else the last line.
func exitDetail(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		lines := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
		detail := lines[len(lines)-1]
		for _, line := range slices.Backward(lines) {
			if strings.HasPrefix(line, "ERROR:") {
				detail = line
				break
			}
		}
		return fmt.Errorf("%w: %s", err, detail)
	}
	return err
}
