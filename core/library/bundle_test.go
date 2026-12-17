package library

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
)

const bundleManifest = `{"schemaVersion":1,"id":"01JF8Z5Q4N2V7XK3M9T6R8W0YC","title":"Paper Lanterns","artist":"Mira Sol",
	"genres":["Pop"],"durationMs":201000,"lyricOffsetMs":0,"duetMode":"solo","singers":[{"id":"A","label":"Singer A","colorSlot":0}],
	"capabilities":{"hasThreeStems":false,"hasTwoStems":false,"hasWordSync":false,"hasPitchMap":false,"hasVideo":false,"videoHasBurnedLyrics":false},
	"assets":{"baseAudio":{"path":"audio/base.opus","mimeType":"audio/ogg","sizeBytes":5,"sha256":"x"},
	          "lyrics":{"path":"lyrics.lrc","mimeType":"text/plain","sizeBytes":20,"sha256":"x"}}}`

var bundleFiles = map[string]string{
	"manifest.json":   bundleManifest,
	"audio/base.opus": "opus!",
	"lyrics.lrc":      "[00:01.00]paper lanterns",
}

func TestBundles(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	folder := filepath.Join(dir, "Paper Lanterns.ksong")
	for name, body := range bundleFiles {
		writeFile(t, filepath.Join(folder, name), body)
	}
	writeFile(t, filepath.Join(dir, "secret"), "outside the bundle")
	archive := filepath.Join(dir, "Zipped.ksong")
	writeZip(t, archive, zip.Store, map[string]string{
		"manifest.json":   strings.Replace(bundleManifest, "01JF8Z5Q4N2V7XK3M9T6R8W0YC", "01JF8Z5Q4N2V7XK3M9T6R8W0YD", 1),
		"audio/base.opus": "zipped",
		"lyrics.lrc":      "[00:01.00]paper lanterns",
	})

	for path, want := range map[string]string{folder: "opus!", archive: "zipped"} {
		id, err := IndexBundle(ctx, db, path)
		if err != nil {
			t.Fatalf("IndexBundle(%s) = %v", path, err)
		}
		s, err := index.GetSong(ctx, db, id)
		if err != nil || s.Path != path || !strings.Contains(string(s.Manifest), `"genres":["Pop"]`) {
			t.Errorf("indexed %s = %+v, %v; want the manifest as written", path, s, err)
		}
		f, err := OpenAsset(path, "audio/base.opus")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Seek(1, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if b, _ := io.ReadAll(f); string(b) != want[1:] {
			t.Errorf("asset of %s from byte 1 = %q, want %q", path, b, want[1:])
		}
		_ = f.Close()
	}
	if found, _ := index.SearchSongs(ctx, db, "lanterns paper", index.Filter{}, 10); len(found) != 2 {
		t.Errorf("search found %d bundles, want 2", len(found))
	}
	if s, _ := index.GetSong(ctx, db, "01JF8Z5Q4N2V7XK3M9T6R8W0YC"); !strings.Contains(s.Lyrics, "paper lanterns") {
		t.Errorf("bundle lyrics = %q", s.Lyrics)
	}

	if _, err := OpenAsset(folder, "../secret"); err == nil {
		t.Error("OpenAsset read a file outside the bundle folder")
	}
	deflated := filepath.Join(dir, "Deflated.ksong")
	writeZip(t, deflated, zip.Deflate, bundleFiles)
	if _, err := OpenAsset(deflated, "audio/base.opus"); err == nil {
		t.Error("OpenAsset streamed a compressed zip entry")
	}
	writeFile(t, filepath.Join(dir, "Broken.ksong", "manifest.json"), `{"title":"no id"}`)
	if _, err := IndexBundle(ctx, db, filepath.Join(dir, "Broken.ksong")); err == nil {
		t.Error("IndexBundle accepted a manifest without an id")
	}
}

// TestEditsOutliveTheIndex checks that the nudge and reviewed live in the bundle, so a fresh index
// reads them back, and that a trashed bundle leaves the library.
func TestEditsOutliveTheIndex(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "Mira Sol - Paper Lanterns.ksong")
	for name, body := range bundleFiles {
		writeFile(t, filepath.Join(path, name), body)
	}
	loose := filepath.Join(t.TempDir(), "Loose.mp3")
	writeFile(t, loose, "audio")
	open := func() *sql.DB {
		t.Helper()
		db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	db := open()
	id, err := IndexBundle(ctx, db, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(ctx, db, index.Song{ID: "loose", Path: loose, Title: "Loose", Artist: "Band", Manifest: []byte(`{"lyricOffsetMs":0}`)}); err != nil {
		t.Fatal(err)
	}
	if m, err := SetLyricOffset(ctx, db, id, -1500); err != nil || !strings.Contains(string(m), `"lyricOffsetMs":-1500`) {
		t.Errorf("SetLyricOffset = %s, %v", m, err)
	}
	if m, err := UpdateManifest(ctx, db, id, map[string]any{"reviewed": true, "warnings": []string{"Careful."}}); err != nil ||
		!strings.Contains(string(m), `"reviewed":true`) || !strings.Contains(string(m), `"lyricOffsetMs":-1500`) {
		t.Errorf("UpdateManifest = %s, %v", m, err)
	}
	if m, err := UpdateManifest(ctx, db, id, map[string]any{"warnings": nil}); err != nil || strings.Contains(string(m), "warnings") {
		t.Errorf("UpdateManifest removing warnings = %s, %v", m, err)
	}
	if m, err := SetLyricOffset(ctx, db, "loose", 300); err != nil || !strings.Contains(string(m), `"lyricOffsetMs":300`) {
		t.Errorf("SetLyricOffset of a loose file = %s, %v; want the index's", m, err)
	}
	if _, err := UpdateManifest(ctx, db, "loose", map[string]any{"reviewed": true}); !errors.Is(err, ErrNotFolderBundle) {
		t.Errorf("UpdateManifest of a loose file = %v", err)
	}
	if err := Trash(ctx, db, "loose"); !errors.Is(err, ErrNotFolderBundle) {
		t.Errorf("Trash of a loose file = %v, want ErrNotFolderBundle", err)
	}
	if _, err := os.Stat(loose); err != nil {
		t.Errorf("Trash moved a loose file: %v", err)
	}
	if err := Trash(ctx, db, "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Trash of an unknown song = %v, want sql.ErrNoRows", err)
	}

	db = open() // encore.db deleted
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	s, err := index.GetSong(ctx, db, id)
	var m Manifest
	if err != nil || json.Unmarshal(s.Manifest, &m) != nil || m.LyricOffsetMs != -1500 || !m.Reviewed || m.Title != "Paper Lanterns" {
		t.Fatalf("rescanned manifest = %s, %v; want the nudge and reviewed kept", s.Manifest, err)
	}
	// ksong bakes the nudge into the lyrics and clears it in manifest.json.
	if err := EditManifest(path, func(m map[string]json.RawMessage) error {
		m["lyricOffsetMs"] = json.RawMessage("0")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := IndexBundle(ctx, db, path); err != nil {
		t.Fatal(err)
	}
	if s, err = index.GetSong(ctx, db, id); err != nil || json.Unmarshal(s.Manifest, &m) != nil || m.LyricOffsetMs != 0 {
		t.Fatalf("manifest after the CLI cleared the nudge = %s, %v; want lyricOffsetMs 0", s.Manifest, err)
	}

	if err := Trash(ctx, db, id); err != nil {
		t.Fatal(err)
	}
	trashed, _ := filepath.Glob(filepath.Join(dir, ".encore-trash", "Mira Sol - Paper Lanterns-*.ksong", "manifest.json"))
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || len(trashed) != 1 {
		t.Errorf("after Trash: bundle %v, trash holds %v", err, trashed)
	}
	if _, err := index.GetSong(ctx, db, id); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("a trashed song is still indexed: %v", err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := index.GetSong(ctx, db, id); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Scan indexed the trash: %v", err)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeZip(t *testing.T, path string, method uint16, files map[string]string) {
	t.Helper()
	f, err := os.Create(path) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, body := range files {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
