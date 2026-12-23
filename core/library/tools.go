package library

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ToolDirs appends where package managers put ffmpeg to path when missing. An app opened from
// the Finder, or a server started by launchd or systemd, gets a bare PATH without them.
func ToolDirs(path string) string {
	dirs := filepath.SplitList(path)
	for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

// Sweep deletes the files in dir (not its folders) neither written nor read for maxAge, such as
// the audio ExtractAudio took out of video songs no one played since, and covers no one saw.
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
