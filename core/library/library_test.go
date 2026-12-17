package library

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/index"
)

func TestParseProbe(t *testing.T) {
	tags, ms, err := parseProbe([]byte(`{"format":{"duration":"201.5","tags":{"TITLE":"Africa"}},"streams":[{"tags":{"ARTIST":"Toto","title":"ignored"}}]}`))
	if err != nil || ms != 201500 || tags["title"] != "Africa" || tags["artist"] != "Toto" {
		t.Errorf("parseProbe = %v %d %v", tags, ms, err)
	}
	if _, _, err := parseProbe([]byte(`{"format":{}}`)); err == nil {
		t.Error("parseProbe accepted a file without a duration")
	}
}

func TestParseLoudness(t *testing.T) {
	for out, want := range map[string]float64{
		"  Integrated loudness:\n    I:         -21.8 LUFS\n    Threshold: -31.8 LUFS": 7.8,
		"    I:          -9.0 LUFS": -5,
		"    I:         -40.0 LUFS": 10, // boost capped
	} {
		if got, err := parseLoudness([]byte(out)); err != nil || got == nil || *got != want {
			t.Errorf("parseLoudness(%q) = %v, %v; want %v", out, got, err, want)
		}
	}
	if got, err := parseLoudness([]byte("    I:         -70.0 LUFS")); got != nil || err != nil {
		t.Errorf("silence = %v, %v; want no gain", got, err)
	}
	if _, err := parseLoudness([]byte("garbage")); err == nil {
		t.Error("parseLoudness accepted output without a summary")
	}
}

func TestTitleFromName(t *testing.T) {
	for _, tc := range []struct{ name, artist, wantTitle, wantArtist string }{
		{"Toto - Africa.mp3", "", "Africa", "Toto"},
		{"Africa.mp3", "", "Africa", ""},
		{"Toto - Africa.mp3", "Tagged", "Toto - Africa", "Tagged"},
	} {
		if title, artist := titleFromName(tc.name, tc.artist); title != tc.wantTitle || artist != tc.wantArtist {
			t.Errorf("titleFromName(%q, %q) = %q, %q", tc.name, tc.artist, title, artist)
		}
	}
}

func TestTagYearsAndGenres(t *testing.T) {
	for date, want := range map[string]string{"1982": "1980s", "2009-04-08": "2000s", "": "", "n/a": ""} {
		if _, decade := yearOf(date); decade != want {
			t.Errorf("yearOf(%q) decade = %q, want %q", date, decade, want)
		}
	}
	if got := genresOf("J-Pop; Anime /Rock,"); !slices.Equal(got, []string{"J-Pop", "Anime", "Rock"}) {
		t.Errorf("genresOf = %q", got)
	}
}

func TestSongIDIsAStableUUID(t *testing.T) {
	id := songID("Toto/Africa.mp3")
	if id != songID("Toto/Africa.mp3") || id == songID("Toto/Rosanna.mp3") {
		t.Error("songID is not stable per path")
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Errorf("songID = %q, not a lowercase version 8 UUID", id)
	}
}

func TestScan(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	song := filepath.Join(dir, "Toto - Africa.wav")
	writeSilence(t, song, 2)
	writeSilence(t, filepath.Join(dir, ".hidden", "x.wav"), 1)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A bundle is one song: the audio inside it is not a song of its own.
	for name, body := range bundleFiles {
		writeFile(t, filepath.Join(dir, "Paper Lanterns.ksong", name), body)
	}
	writeSilence(t, filepath.Join(dir, "Paper Lanterns.ksong", "audio", "stem.wav"), 1)

	if n, err := Scan(ctx, db, dir); err != nil || n != 2 {
		t.Fatalf("Scan = %d, %v; want a song and a bundle", n, err)
	}
	found, err := index.SearchSongs(ctx, db, "africa", index.Filter{}, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("search after scan = %d results, %v", len(found), err)
	}
	var m Manifest
	if err := json.Unmarshal(found[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Title != "Africa" || m.Artist != "Toto" || m.DurationMs != 2000 || m.Assets["baseAudio"].MimeType != "audio/wav" {
		t.Errorf("manifest = %+v", m)
	}

	if n, err := Scan(ctx, db, dir); err != nil || n != 0 {
		t.Errorf("rescan of unchanged files = %d, %v; want 0", n, err)
	}

	// A lyrics file dropped beside the song is a change: its words become searchable.
	lrc := filepath.Join(dir, "Toto - Africa.lrc")
	if err := os.WriteFile(lrc, []byte("[00:00.50]<00:00.50>Zib <00:00.80>zab <00:01.20>zorbles <00:01.80>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, time.Time{}, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n, err := Scan(ctx, db, dir); err != nil || n != 1 {
		t.Errorf("rescan after adding lyrics = %d, %v; want 1", n, err)
	}
	found, err = index.SearchSongs(ctx, db, "zorbles", index.Filter{}, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("lyric search = %d results, %v", len(found), err)
	}
	if err := json.Unmarshal(found[0], &m); err != nil || !m.Capabilities.HasWordSync {
		t.Errorf("word-timed lyrics not flagged: %+v %v", m.Capabilities, err)
	}

	if err := os.Remove(song); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 1 {
		t.Errorf("after deleting a file %d songs are indexed, want only the bundle", len(found))
	}
	// An emptied folder looks like an unmounted drive: its songs stay.
	if err := os.RemoveAll(filepath.Join(dir, "Paper Lanterns.ksong")); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 1 {
		t.Errorf("an empty folder dropped its songs: %d left", len(found))
	}
	// Scanning another music folder leaves this one's songs alone.
	other := t.TempDir()
	writeSilence(t, filepath.Join(other, "Toto - Africa.wav"), 1)
	if _, err := Scan(ctx, db, other); err != nil {
		t.Fatal(err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 2 {
		t.Errorf("after scanning another folder %d songs are indexed, want both folders' songs", len(found))
	}
}

// TestSongIDsFromWholePaths checks that the same file name in two music folders makes two songs,
// and that a song indexed with an id from its folder-relative path gets the new id, keeping its
// lyric nudge.
func TestSongIDsFromWholePaths(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a, b := folderPath(t.TempDir()), folderPath(t.TempDir())
	for _, dir := range []string{a, b} {
		writeSilence(t, filepath.Join(dir, "Toto - Africa.wav"), 1)
		if _, err := Scan(ctx, db, dir); err != nil {
			t.Fatal(err)
		}
	}
	if found, _ := index.SearchSongs(ctx, db, "africa", index.Filter{}, 10); len(found) != 2 {
		t.Fatalf("the same file name in two folders made %d songs, want 2", len(found))
	}

	song := filepath.Join(a, "Toto - Africa.wav")
	s, err := index.GetSong(ctx, db, songID(song))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(song)
	if err != nil {
		t.Fatal(err)
	}
	old := songID("Toto - Africa.wav") // the id from before
	if err := index.PutSong(ctx, db, index.Song{
		ID: old, Path: song, Size: info.Size(), ModTime: info.ModTime().UnixNano(),
		Title: "Africa", Artist: "Toto", Manifest: s.Manifest,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := index.SetLyricOffset(ctx, db, old, 400); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, a); err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if s, err := index.GetSong(ctx, db, songID(song)); err != nil || json.Unmarshal(s.Manifest, &m) != nil || m.LyricOffsetMs != 400 || m.ID != songID(song) {
		t.Errorf("after the rescan: %s, %v; want the new id with the nudge kept", s.Manifest, err)
	}
	if _, err := index.GetSong(ctx, db, old); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("the old id is still indexed: %v", err)
	}
}

func TestOfflineFolder(t *testing.T) {
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	notes := filepath.Join(dir, "notes.txt")
	writeFile(t, notes, "hi")
	drive := filepath.Join(dir, "drive")
	if err := os.Mkdir(drive, 0o750); err != nil {
		t.Fatal(err)
	}
	put := func(id, path string) {
		t.Helper()
		if err := index.PutSong(ctx, db, index.Song{ID: id, Path: path, Title: id, Artist: "Someone", Manifest: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	put("s-beside", filepath.Join(dir, "drive0", "Beside.ksong")) // a folder whose name starts like it
	for path, want := range map[string]bool{dir: true, drive: true, notes: false, filepath.Join(dir, "missing"): false} {
		if got := Reachable(ctx, db, path); got != want {
			t.Errorf("Reachable(%s) = %v, want %v", path, got, want)
		}
	}
	put("s-on-drive", filepath.Join(drive, "Song.ksong"))
	if Reachable(ctx, db, drive) {
		t.Error("an empty folder the index has songs in is reachable")
	}
	if _, err := Scan(ctx, db, drive); !errors.Is(err, ErrFolderOffline) {
		t.Errorf("Scan of an unplugged drive's mount point = %v, want ErrFolderOffline", err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 2 {
		t.Errorf("Scan of an unplugged drive left %d songs, want both", len(found))
	}
}

func TestScanSweepsCrashedSaves(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, ".saving-1"), filepath.Join(dir, ".saving-2")
	for _, d := range []string{old, fresh} {
		writeFile(t, filepath.Join(d, "audio.m4a"), "audio")
	}
	if err := os.Chtimes(old, time.Time{}, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a crashed save's folder is still there: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a save in progress was removed: %v", err)
	}
}

func TestScanDuplicateAndMovedBundles(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dir := t.TempDir()
	first, copied := filepath.Join(dir, "A.ksong"), filepath.Join(dir, "B.ksong")
	for _, bundle := range []string{first, copied} {
		for name, body := range bundleFiles {
			writeFile(t, filepath.Join(bundle, name), body)
		}
	}
	const id = "01JF8Z5Q4N2V7XK3M9T6R8W0YC"
	for scan := range 4 {
		if _, err := Scan(ctx, db, dir); err != nil {
			t.Fatal(err)
		}
		if s, err := index.GetSong(ctx, db, id); err != nil || s.Path != first {
			t.Fatalf("scan %d: song at %q, %v; want it to stay at %q", scan+1, s.Path, err, first)
		}
	}
	if _, err := SetLyricOffset(ctx, db, id, 250); err != nil {
		t.Fatal(err)
	}

	// Its copy deleted and the bundle moved within the folder, it keeps its row and offset.
	if err := os.RemoveAll(copied); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "Moved", "A.ksong")
	if err := os.MkdirAll(filepath.Dir(moved), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	s, err := index.GetSong(ctx, db, id)
	var m Manifest
	if err != nil || s.Path != moved || json.Unmarshal(s.Manifest, &m) != nil || m.LyricOffsetMs != 250 {
		t.Errorf("moved bundle: at %q (%v), lyricOffsetMs %d; want %q and 250", s.Path, err, m.LyricOffsetMs, moved)
	}

	// Renamed by case only: on a case-insensitive disk the old name still opens it, and it is the
	// same folder, not a copy.
	renamed := filepath.Join(dir, "Moved", "a.ksong")
	if err := os.Rename(moved, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(moved); err == nil {
		if _, err := Scan(ctx, db, dir); err != nil {
			t.Fatal(err)
		}
		s, err := index.GetSong(ctx, db, id)
		if err != nil || s.Path != renamed || json.Unmarshal(s.Manifest, &m) != nil || m.LyricOffsetMs != 250 {
			t.Errorf("bundle renamed by case: at %q (%v), lyricOffsetMs %d; want %q and 250", s.Path, err, m.LyricOffsetMs, renamed)
		}
	}

	// Another song's folder overwritten with a copy of this one: that song is gone.
	const otherID = "01JF8Z5Q4N2V7XK3M9T6R8W0YD"
	other := filepath.Join(dir, "C.ksong")
	for name, body := range bundleFiles {
		writeFile(t, filepath.Join(other, name), strings.Replace(body, id, otherID, 1))
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(other, "manifest.json"), bundleFiles["manifest.json"])
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(other, "manifest.json"), later, later); err != nil {
		t.Fatal(err)
	}
	for scan := range 2 {
		if _, err := Scan(ctx, db, dir); err != nil {
			t.Fatal(err)
		}
		if s, err := index.GetSong(ctx, db, otherID); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("scan %d: the overwritten song is still at %q, %v", scan+1, s.Path, err)
		}
		if s, err := index.GetSong(ctx, db, id); err != nil || s.Path == other {
			t.Errorf("scan %d: the song is at %q, %v; want it to stay where it was", scan+1, s.Path, err)
		}
	}
}

func TestWatch(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	gone := filepath.Join(t.TempDir(), "Gone.wav") // a song of a folder no longer in the library
	if err := index.PutSong(ctx, db, index.Song{ID: "gone", Path: gone, Title: "Gone", Artist: "Someone", Manifest: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	folders := NewFolders(db, []string{dir})
	added := t.TempDir()
	writeSilence(t, filepath.Join(added, "Second Folder.wav"), 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		Watch(ctx, db, folders, time.Hour) // only a new folder wakes it before the hour
	}()
	waitFor := func(q string, want int) bool {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if found, _ := index.SearchSongs(ctx, db, q, index.Filter{}, 10); len(found) == want {
				return true
			}
		}
		return false
	}
	if !waitFor("gone", 0) {
		t.Error("a song under no music folder stayed")
	}
	if _, err := folders.Add(ctx, added); err != nil {
		t.Fatal(err)
	}
	if !waitFor("second", 1) {
		t.Error("the songs of an added folder were not indexed right away")
	}
	list, err := folders.List(ctx)
	if err != nil || len(list) != 2 || !list[0].Pinned || list[1].Songs != 1 || !list[1].Connected {
		t.Errorf("List = %+v, %v", list, err)
	}
	cancel()
	<-done
}

// writeSilence writes a mono 8 kHz 16-bit WAV file of the given length.
func writeSilence(t *testing.T, path string, seconds uint32) {
	t.Helper()
	const rate = 8000
	size := rate * 2 * seconds
	data := make([]byte, size)
	header := []any{
		[4]byte{'R', 'I', 'F', 'F'},
		36 + size,
		[4]byte{'W', 'A', 'V', 'E'},
		[4]byte{'f', 'm', 't', ' '},
		uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16),
		[4]byte{'d', 'a', 't', 'a'},
		size,
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path) //nolint:gosec // test temp dir
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for _, v := range header {
		if err := binary.Write(f, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
}

func TestVideoSongs(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	video := filepath.Join(dir, "Toto - Africa (Karaoke).mp4")
	if out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=64x36:d=1",
		"-f", "lavfi", "-i", "sine=d=1", "-shortest", "-c:v", "mpeg4", "-c:a", "aac", video).CombinedOutput(); err != nil {
		t.Fatalf("make test video: %v %s", err, out)
	}
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if n, err := Scan(ctx, db, dir); err != nil || n != 1 {
		t.Fatalf("Scan = %d, %v", n, err)
	}
	found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10)
	var m Manifest
	if err := json.Unmarshal(found[0], &m); err != nil {
		t.Fatal(err)
	}
	if !m.Capabilities.HasVideo || !m.Capabilities.VideoHasBurnedLyrics || m.Assets["video"].MimeType != "video/mp4" || len(m.Assets) != 1 {
		t.Errorf("video manifest = %+v %+v", m.Capabilities, m.Assets)
	}

	dst := filepath.Join(t.TempDir(), "audio", "a.m4a")
	if err := ExtractAudio(ctx, video, dst); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "stream=codec_type", "-of", "csv=p=0", dst).Output()
	if err != nil || strings.TrimSpace(string(out)) != "audio" {
		t.Errorf("extracted file streams = %q, %v; want one audio stream", out, err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestSidecarFindsUltraStarSongsByTheirMP3(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "Duet Star [instrumental].mp3")
	writeFile(t, audio, "mp3")
	writeFile(t, filepath.Join(dir, "Ultra Pair - Duet Star.txt"), "#TITLE:Duet Star\n#MP3:duet star [Instrumental].mp3\n#BPM:120\n: 0 4 60 Sing\nE\n")
	writeFile(t, filepath.Join(dir, "notes.txt"), "not a song")
	if txt, ok := Sidecar(audio); !ok || filepath.Base(txt) != "Ultra Pair - Duet Star.txt" {
		t.Errorf("Sidecar = %q, %v; want the UltraStar song naming it", txt, ok)
	}
	writeFile(t, filepath.Join(dir, "Duet Star [instrumental].lrc"), "[00:01.00]hi")
	if txt, _ := Sidecar(audio); filepath.Ext(txt) != ".lrc" {
		t.Errorf("Sidecar = %q; a file with the audio's name comes first", txt)
	}
	other := filepath.Join(dir, "Other.mp3")
	writeFile(t, other, "mp3")
	if txt, ok := Sidecar(other); ok {
		t.Errorf("Sidecar(Other.mp3) = %q; no song names it", txt)
	}
}

func TestCDGSongs(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	writeSilence(t, filepath.Join(dir, "Toto - Africa.wav"), 1)
	writeFile(t, filepath.Join(dir, "Toto - Africa.cdg"), strings.Repeat("\x09", 24))
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if n, err := Scan(ctx, db, dir); err != nil || n != 1 {
		t.Fatalf("Scan = %d, %v; want one song (the .cdg is not a song)", n, err)
	}
	found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10)
	var m Manifest
	if err := json.Unmarshal(found[0], &m); err != nil {
		t.Fatal(err)
	}
	video := m.Assets["video"]
	if video.Path != "Toto - Africa.cdg" || video.MimeType != CDGType || video.SizeBytes != 24 ||
		!m.Capabilities.HasVideo || !m.Capabilities.VideoHasBurnedLyrics || m.Source.Type != "legacy_cdg" {
		t.Errorf("CDG manifest = %+v", m)
	}
}

func TestZippedCDGSongs(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	wav := filepath.Join(t.TempDir(), "silence.wav")
	writeSilence(t, wav, 1)
	b, err := os.ReadFile(wav) //nolint:gosec // test temp dir
	if err != nil {
		t.Fatal(err)
	}
	audio, graphics := string(b), strings.Repeat("\x09", 24)
	// A song a zip, as MP3+G songs ship, and a pack of them; a lone audio file and a name
	// reaching out of the zip are no songs.
	writeZip(t, filepath.Join(dir, "Toto - Africa.zip"), zip.Deflate, map[string]string{
		"Toto - Africa.wav": audio, "Toto - Africa.CDG": graphics,
	})
	writeZip(t, filepath.Join(dir, "Pack.zip"), zip.Deflate, map[string]string{
		"Vol 1/A - One.wav": audio, "Vol 1/A - One.cdg": graphics,
		"Vol 1/B - Two.wav": audio, "Vol 1/B - Two.cdg": graphics,
		"Vol 1/Lone.wav": audio, "../Out.wav": audio, "../Out.cdg": graphics,
	})
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if n, err := Scan(ctx, db, dir); err != nil || n != 3 {
		t.Fatalf("Scan = %d, %v; want the three songs with graphics", n, err)
	}
	if n, err := Scan(ctx, db, dir); err != nil || n != 0 {
		t.Fatalf("rescan = %d, %v; want unchanged zips skipped", n, err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 3 {
		t.Fatalf("after rescan %d songs; want 3 kept", len(found))
	}
	s, err := index.GetSong(ctx, db, songID(filepath.Join(dir, "Pack.zip", "Vol 1", "B - Two.wav")))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(s.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.Title != "Two" || m.Artist != "B" || m.Assets["video"].MimeType != CDGType || m.Source.Type != "legacy_cdg" {
		t.Errorf("zipped CDG manifest = %+v", m)
	}
	// Both files play out of the zip, the graphics whatever the case of their extension.
	africa, err := index.GetSong(ctx, db, songID(filepath.Join(dir, "Toto - Africa.zip", "Toto - Africa.wav")))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		s.Path: audio, filepath.Join(filepath.Dir(africa.Path), "Toto - Africa.cdg"): graphics,
	} {
		f, _, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil || string(got) != want {
			t.Errorf("Open(%s) = %d bytes, %v", path, len(got), err)
		}
	}
	if err := os.Remove(filepath.Join(dir, "Pack.zip")); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 1 {
		t.Errorf("after removing the pack %d songs; want 1", len(found))
	}
}

func TestUltraStarDuet(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	ctx := t.Context()
	dir := t.TempDir()
	writeSilence(t, filepath.Join(dir, "song.wav"), 1)
	txt := "#TITLE:Duet Star\n#ARTIST:Ultra Pair\n#BPM:120\n#GAP:0\nP1\n: 0 4 60 Sing\nP2\n: 4 4 60 Too\nE\n"
	if err := os.WriteFile(filepath.Join(dir, "song.txt"), []byte(txt), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := Scan(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10)
	var m Manifest
	if err := json.Unmarshal(found[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Title != "Duet Star" || m.Artist != "Ultra Pair" || m.Source.Type != "legacy_ultrastar" ||
		m.DuetMode != "duet" || len(m.Singers) != 2 || !m.Capabilities.HasWordSync {
		t.Errorf("UltraStar manifest = %+v", m)
	}
}
