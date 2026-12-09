package library

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

	if n, err := Scan(ctx, db, dir); err != nil || n != 1 {
		t.Fatalf("Scan = %d, %v; want 1 song", n, err)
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
	if err := os.WriteFile(lrc, []byte("[00:00.50]<00:00.50>I <00:00.80>hear <00:01.20>drums <00:01.80>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lrc, time.Time{}, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n, err := Scan(ctx, db, dir); err != nil || n != 1 {
		t.Errorf("rescan after adding lyrics = %d, %v; want 1", n, err)
	}
	found, err = index.SearchSongs(ctx, db, "drums", index.Filter{}, 10)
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
	if found, _ := index.SearchSongs(ctx, db, "", index.Filter{}, 10); len(found) != 0 {
		t.Errorf("deleted file still indexed: %d songs", len(found))
	}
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
