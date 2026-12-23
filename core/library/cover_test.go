package library

import (
	"errors"
	"image/jpeg"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCover(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir, cache := t.TempDir(), filepath.Join(t.TempDir(), "covers")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), ffmpeg, append([]string{"-v", "error"}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // test arguments
			t.Fatalf("ffmpeg: %v: %s", err, out)
		}
	}
	// Pictures told apart by their shape, wider than a cover gets.
	picture := func(name, size string) string {
		path := filepath.Join(dir, name)
		run("-f", "lavfi", "-i", "color=red:s="+size, "-frames:v", "1", path)
		return path
	}
	song := func(name string) string {
		path := filepath.Join(dir, name)
		writeSilence(t, path, 1)
		return path
	}
	bare, named, star := song("bare.wav"), song("Named.wav"), song("star.wav")
	tagged := filepath.Join(dir, "tagged.mp3")
	run("-i", bare, "-i", picture("art.png", "1200x300"), "-map", "0", "-map", "1", "-disposition:v", "attached_pic", tagged)
	if err := os.WriteFile(filepath.Join(dir, "star.txt"), []byte("#TITLE:Star\n#COVER:Star [CO].jpg\n#BPM:150\n: 0 2 4 Hey\nE\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Cover(t.Context(), bare, cache); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a song without a picture: %v, want fs.ErrNotExist", err)
	}
	if _, err := Cover(t.Context(), filepath.Join(dir, "pack.zip", "song.mp3"), cache); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a song in a zip: %v, want fs.ErrNotExist", err)
	}
	picture("named.PNG", "1200x600")
	picture("star [co].jpg", "600x600")
	picture("Folder.jpg", "300x600")
	for name, tc := range map[string]struct {
		song string
		w, h int
	}{
		"beside the song, whatever its case": {named, 600, 300},
		"named by UltraStar":                 {star, 600, 600},
		"in the tags, before the folder's":   {tagged, 600, 150},
		"the folder's, small already":        {bare, 300, 600},
	} {
		path, err := Cover(t.Context(), tc.song, cache)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		f, err := os.Open(path) //nolint:gosec // a test file
		if err != nil {
			t.Fatal(err)
		}
		got, err := jpeg.DecodeConfig(f)
		_ = f.Close()
		if err != nil || got.Width != tc.w || got.Height != tc.h {
			t.Errorf("%s: %dx%d, %v; want %dx%d", name, got.Width, got.Height, err, tc.w, tc.h)
		}
		if again, err := Cover(t.Context(), tc.song, cache); err != nil || again != path {
			t.Errorf("%s, asked again: %q, %v; want %q", name, again, err, path)
		}
	}
}
