package library

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
)

func TestFolders(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := folderPath(t.TempDir())
	pinned, music := filepath.Join(root, "pinned"), filepath.Join(root, "music")
	for _, d := range []string{pinned, filepath.Join(music, "sub")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "song.mp3")
	writeFile(t, file, "audio")
	folders := NewFolders(db, []string{pinned, pinned})

	added, err := folders.Add(ctx, music)
	if err != nil || added.Path != music {
		t.Fatalf("Add = %+v, %v", added, err)
	}
	select {
	case <-folders.wake:
	default:
		t.Error("Add did not ask Watch to scan")
	}
	for path, why := range map[string]string{
		"relative/music":               "a relative path",
		filepath.Join(root, "missing"): "a missing folder",
		file:                           "a file",
		filepath.Join(music, "sub"):    "a folder inside one",
		root:                           "a folder holding one",
		music:                          "a folder already added",
		pinned:                         "a pinned folder",
		string(filepath.Separator):     "the root of the disk",
	} {
		var fe FolderError
		if _, err := folders.Add(ctx, path); !errors.As(err, &fe) {
			t.Errorf("Add of %s = %v, want a FolderError", why, err)
		}
	}

	list, err := folders.List(ctx)
	if err != nil || len(list) != 2 || list[0].Path != pinned || !list[0].Pinned || list[1].Path != music || list[1].Pinned || !list[1].Connected {
		t.Fatalf("List = %+v, %v; want the pinned folder once, then the added one", list, err)
	}
	if err := folders.Remove(ctx, list[0].ID); !errors.Is(err, ErrFolderPinned) {
		t.Errorf("Remove of the pinned folder = %v, want ErrFolderPinned", err)
	}
	if err := folders.Remove(ctx, "nope"); !errors.Is(err, ErrNoFolder) {
		t.Errorf("Remove of an unknown folder = %v, want ErrNoFolder", err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "s", Path: filepath.Join(music, "a.mp3"), Manifest: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := folders.Remove(ctx, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if paths, _ := folders.Paths(ctx); !slices.Equal(paths, []string{pinned}) {
		t.Errorf("Paths after Remove = %q", paths)
	}
	if _, err := index.GetSong(ctx, db, "s"); err == nil {
		t.Error("a removed folder's song stayed")
	}
	if _, err := os.Stat(music); err != nil {
		t.Errorf("Remove touched the folder on disk: %v", err)
	}

	// An unplugged drive: its mount point is empty while the index holds its songs.
	drive := filepath.Join(root, "drive")
	if err := os.Mkdir(drive, 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(drive, "x.mp3"), "audio")
	if _, err := folders.Add(ctx, drive); err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "d", Path: filepath.Join(drive, "Song.mp3"), Manifest: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(drive, "x.mp3")); err != nil {
		t.Fatal(err)
	}
	if off, err := folders.Unreachable(ctx); err != nil || !slices.Equal(off, []string{drive}) {
		t.Errorf("Unreachable = %q, %v; want the drive", off, err)
	}
}

func TestBrowse(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"b-Band", "A-Artist", ".hidden"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(dir, "song.mp3"), "audio")
	l, err := Browse(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range l.Folders {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"A-Artist", "b-Band"}) || l.Parent != filepath.Dir(dir) || l.Folders[0].Path != filepath.Join(dir, "A-Artist") {
		t.Errorf("Browse = %+v; want the two visible folders by name, and the parent", l)
	}
	start, err := Browse("")
	if err != nil || len(start.Folders) == 0 || start.Path != "" {
		t.Errorf("Browse(\"\") = %+v, %v; want the places to start from", start, err)
	}
	var fe FolderError
	for _, bad := range []string{"relative", filepath.Join(dir, "missing")} {
		if _, err := Browse(bad); !errors.As(err, &fe) {
			t.Errorf("Browse(%q) = %v, want a FolderError", bad, err)
		}
	}
}
