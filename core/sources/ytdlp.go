package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
}

// YtDlp searches and fetches online audio with the user-installed yt-dlp CLI (plan §3.1).
type YtDlp struct {
	bin      string
	cacheDir string

	mu       sync.Mutex
	locks    map[string]*sync.Mutex
	searches map[string]search
}

// search is a cached flat search.
type search struct {
	at    time.Time
	found []Candidate
}

// searchTTL is how long a search's results are reused: guests at one party search the same songs,
// and the external site should not see every keystroke of it (plan §3.5).
const searchTTL = 10 * time.Minute

// NewYtDlp finds yt-dlp on PATH; fetched audio is kept in cacheDir.
func NewYtDlp(cacheDir string) (*YtDlp, error) {
	bin, err := exec.LookPath("yt-dlp")
	if err != nil {
		return nil, errors.New("yt-dlp not found on PATH")
	}
	return &YtDlp{bin: bin, cacheDir: cacheDir, locks: map[string]*sync.Mutex{}, searches: map[string]search{}}, nil
}

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ValidID reports whether id is a YouTube video id, the only ids Search returns.
func ValidID(id string) bool { return videoID.MatchString(id) }

func watchURL(id string) string { return "https://www.youtube.com/watch?v=" + id }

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

	args := []string{"--flat-playlist", "--dump-single-json", "--no-warnings", "--", "ytsearch" + strconv.Itoa(limit) + ":" + q}
	out, err := exec.CommandContext(ctx, y.bin, args...).Output() //nolint:gosec // fixed binary, query is one argument after "--"
	if err != nil {
		return nil, fmt.Errorf("yt-dlp search: %w", exitDetail(err))
	}
	found, err := parseSearch(out)
	if err != nil {
		return nil, err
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
		c := Candidate{ID: e.ID, URL: watchURL(e.ID), Title: e.Title, Channel: e.Channel, DurationMs: int64(e.Duration * 1000)}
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
// decode, fetching it on first use. Concurrent calls for one id share one download.
// shortcut: the cache only grows; evict old files (or move them into the library) later.
func (y *YtDlp) Audio(ctx context.Context, id string) (string, error) {
	if !ValidID(id) {
		return "", fmt.Errorf("not a video id: %q", id)
	}
	path := filepath.Join(y.cacheDir, id+".m4a")
	y.mu.Lock()
	lock, ok := y.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		y.locks[id] = lock
	}
	y.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()

	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(y.cacheDir, 0o750); err != nil {
		return "", err
	}
	// -x converts anything but m4a with ffmpeg; yt-dlp writes the final name only when done.
	cmd := exec.CommandContext(ctx, y.bin, "--no-playlist", "--quiet", "--no-warnings", "--no-progress", //nolint:gosec // fixed binary, validated id
		"-f", "bestaudio[ext=m4a]/bestaudio", "-x", "--audio-format", "m4a",
		"-o", filepath.Join(y.cacheDir, id+".%(ext)s"), "--", watchURL(id))
	if _, err := cmd.Output(); err != nil {
		return "", fmt.Errorf("yt-dlp: %w", exitDetail(err))
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("yt-dlp wrote no m4a: %w", err)
	}
	return path, nil
}

// exitDetail adds the last line yt-dlp printed on stderr to its exit error.
func exitDetail(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		lines := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
		return fmt.Errorf("%w: %s", err, lines[len(lines)-1])
	}
	return err
}
