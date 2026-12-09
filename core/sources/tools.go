package sources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Available reports whether yt-dlp is on PATH now; a nil YtDlp has none.
func (y *YtDlp) Available() bool {
	if y == nil {
		return false
	}
	_, err := bin()
	return err == nil
}

// versionTTL is how long Version reuses what yt-dlp said.
const versionTTL = 10 * time.Minute

// Version is yt-dlp's version, or "" when it cannot be read.
func (y *YtDlp) Version(ctx context.Context) string {
	if y == nil {
		return ""
	}
	ytdlp, err := bin()
	if err != nil {
		return ""
	}
	y.mu.Lock()
	v, at := y.version, y.versionAt
	y.mu.Unlock()
	if v != "" && time.Since(at) < versionTTL {
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second) // a hung yt-dlp must not hang system info
	defer cancel()
	out, err := exec.CommandContext(ctx, ytdlp, "--version").Output() //nolint:gosec // fixed binary and argument
	if err != nil {
		return ""
	}
	v = strings.TrimSpace(string(out))
	y.mu.Lock()
	y.version, y.versionAt = v, time.Now()
	y.mu.Unlock()
	return v
}

// ToolDirs appends where package managers put ffmpeg, yt-dlp and uv's tools to path when missing.
// An app opened from the Finder gets launchd's PATH, which has none of them.
func ToolDirs(path string) string {
	dirs := filepath.SplitList(path)
	extra := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		extra = append(extra, filepath.Join(home, ".local", "bin"))
	}
	for _, d := range extra {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

// explanations are known yt-dlp errors: a sentence for the user and the lower-case words of
// yt-dlp's message that mark it, checked in order.
var explanations = []struct {
	sentence string
	marks    []string
}{
	{"YouTube wants proof that yt-dlp is not a bot: update yt-dlp, or try again later.", []string{"not a bot"}},
	{"YouTube is rate-limiting this network: try again later.", []string{"http error 429", "too many requests", "rate-limited"}},
	{"This video is age-restricted.", []string{"confirm your age", "age-restricted", "age restricted"}},
	{"This video is blocked in your country.", []string{"available in your country"}},
	{"This video was removed or is private.", []string{"private video", "video unavailable", "has been removed"}},
	{"yt-dlp needs updating: run `brew upgrade yt-dlp` (or `pipx upgrade yt-dlp`).", []string{"nsig", "signature", "unable to extract", "requested format is not available"}},
}

// Explain turns a yt-dlp error into one sentence for the user, or "" when it is not a known one.
func Explain(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "yt-dlp is not installed: install it with `brew install yt-dlp`."
	}
	msg := strings.ToLower(err.Error())
	for _, e := range explanations {
		if slices.ContainsFunc(e.marks, func(m string) bool { return strings.Contains(msg, m) }) {
			return e.sentence
		}
	}
	return ""
}
