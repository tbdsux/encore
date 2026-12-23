package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/encore-karaoke/encore/core/lyrics"
)

// pictureTypes are the pictures the library takes as covers, by extension.
var pictureTypes = []string{".jpg", ".jpeg", ".png", ".webp"}

// coverSlots bounds the ffmpeg runs making covers: a library shows many songs at once.
var coverSlots = make(chan struct{}, 4)

// Cover returns the path of a small JPEG of a loose song's cover, made on first use and kept in
// cacheDir: the picture named after the song (or by its UltraStar #COVER), else the one in its
// tags, else its folder's cover or folder picture. fs.ErrNotExist when there is none, as for a
// song in a zip.
func Cover(ctx context.Context, song, cacheDir string) (string, error) {
	for _, src := range coverSources(song) {
		path, err := smallPicture(ctx, src, cacheDir)
		if !errors.Is(err, fs.ErrNotExist) {
			return path, err
		}
	}
	return "", fs.ErrNotExist
}

// coverSources lists the files that may hold a song's cover, best first.
func coverSources(song string) []string {
	dir := filepath.Dir(song)
	entries, _ := os.ReadDir(dir) // unreadable, or in a zip: no pictures
	files := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() {
			files[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
		}
	}
	var sources []string
	add := func(name string) {
		if path, ok := files[strings.ToLower(name)]; ok {
			sources = append(sources, path)
		}
	}
	for _, ext := range pictureTypes {
		add(strings.TrimSuffix(filepath.Base(song), filepath.Ext(song)) + ext)
	}
	if txt, ok := Sidecar(song); ok {
		if head, err := readHead(txt, 8<<10); err == nil && lyrics.IsUltraStar(head) {
			header, _, _ := lyrics.ParseUltraStar(head)
			add(header["COVER"])
		}
	}
	if _, video, _ := MediaType(song); !video { // a video's first picture is the video itself
		sources = append(sources, song)
	}
	for _, name := range []string{"cover", "folder"} {
		for _, ext := range pictureTypes {
			add(name + ext)
		}
	}
	return sources
}

// smallPicture writes the first picture in src, at most 600 pixels wide, to a JPEG in cacheDir and
// returns its path. The JPEG is named after src's path, size and time, so a changed file gets a
// new one; an empty one remembers that src has no picture (fs.ErrNotExist).
func smallPicture(ctx context.Context, src, cacheDir string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("%s: %w", src, fs.ErrNotExist)
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", src, info.Size(), info.ModTime().UnixNano()))
	dst := filepath.Join(cacheDir, hex.EncodeToString(sum[:])+".jpg")
	made, err := os.Stat(dst)
	if err != nil {
		if made, err = makePicture(ctx, src, dst); err != nil {
			return "", err
		}
	}
	if made.Size() == 0 {
		return "", fmt.Errorf("%s has no picture: %w", src, fs.ErrNotExist)
	}
	return dst, nil
}

// makePicture makes smallPicture's file. A partial file never lands at dst, so concurrent calls
// for one song are safe.
func makePicture(ctx context.Context, src, dst string) (fs.FileInfo, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("ffmpeg not found: install it to show covers")
	}
	select {
	case coverSlots <- struct{}{}:
		defer func() { <-coverSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "cover-*.jpg")
	if err != nil {
		return nil, err
	}
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = exec.CommandContext(ctx, ffmpeg, "-v", "error", "-y", "-i", src, "-map", "0:v:0", "-frames:v", "1", //nolint:gosec // our own arguments; paths from the index
		"-vf", "scale='min(600,iw)':-2", "-q:v", "4", "-f", "mjpeg", tmp.Name()).Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failed := (*exec.ExitError)(nil); errors.As(err, &failed) { // no picture, or none ffmpeg reads
		err = os.Truncate(tmp.Name(), 0)
	}
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return nil, err
	}
	return os.Stat(dst)
}
