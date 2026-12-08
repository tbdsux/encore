package library

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/lyrics"
)

// AudioTypes maps the audio file extensions the library picks up to their MIME types.
var AudioTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".wav":  "audio/wav",
}

// VideoTypes maps the video file extensions the library picks up (karaoke and music videos) to
// their MIME types. Their audio plays from ExtractAudio's copy; the video plays muted beside it.
var VideoTypes = map[string]string{
	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".mov":  "video/quicktime",
	".webm": "video/webm",
}

// MediaType returns the MIME type of a file the library plays, by extension, and whether it is a
// video.
func MediaType(path string) (mime string, video, ok bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if mime, ok := VideoTypes[ext]; ok {
		return mime, true, true
	}
	mime, ok = AudioTypes[ext]
	return mime, false, ok
}

// Manifest is the subset of manifest.schema.json the library fills in for a loose audio file.
type Manifest struct {
	SchemaVersion int              `json:"schemaVersion"`
	ID            string           `json:"id"`
	Title         string           `json:"title"`
	Artist        string           `json:"artist"`
	Album         string           `json:"album,omitempty"`
	DurationMs    int64            `json:"durationMs"`
	LufsGainDb    *float64         `json:"lufsGainDb,omitempty"`
	LyricOffsetMs int              `json:"lyricOffsetMs"`
	DuetMode      string           `json:"duetMode"`
	Singers       []Singer         `json:"singers"`
	Capabilities  Capabilities     `json:"capabilities"`
	Assets        map[string]Asset `json:"assets"`
	Source        Source           `json:"source"`
}

// Singer is a singer slot (manifest.schema.json#/$defs/singer).
type Singer struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	ColorSlot int    `json:"colorSlot"`
}

// Capabilities are the manifest's UI badge flags.
type Capabilities struct {
	HasThreeStems        bool `json:"hasThreeStems"`
	HasTwoStems          bool `json:"hasTwoStems"`
	HasWordSync          bool `json:"hasWordSync"`
	HasPitchMap          bool `json:"hasPitchMap"`
	HasVideo             bool `json:"hasVideo"`
	VideoHasBurnedLyrics bool `json:"videoHasBurnedLyrics"`
}

// Asset is one file of a song (manifest.schema.json#/$defs/asset).
type Asset struct {
	Path      string `json:"path"`
	MimeType  string `json:"mimeType"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
}

// Source records where a song came from.
type Source struct {
	Type       string `json:"type"`
	Reference  string `json:"reference,omitempty"`
	ImportedAt string `json:"importedAt,omitempty"`
}

// Scan indexes every audio file under dir: new and changed files are probed with ffprobe and
// stored, files that are gone are removed. Unchanged files are skipped, so rescans are cheap; a
// lyrics sidecar added or edited beside a file counts as a change.
// shortcut: one file at a time and only when called (at startup); add a folder watcher and a
// worker pool when libraries get big.
func Scan(ctx context.Context, db *sql.DB, dir string) (indexed int, err error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, errors.New("ffprobe not found: install ffmpeg to scan a music folder")
	}
	ffmpeg, _ := exec.LookPath("ffmpeg") // without it songs play unnormalized
	dir, err = filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	known, err := index.SongStamps(ctx, db)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if strings.HasPrefix(d.Name(), ".") && path != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		mime, _, ok := MediaType(path)
		if d.IsDir() || !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		seen[path] = true
		modTime := info.ModTime().UnixNano()
		if lrc, ok := Sidecar(path); ok {
			if s, err := os.Stat(lrc); err == nil {
				modTime = max(modTime, s.ModTime().UnixNano())
			}
		}
		if k, ok := known[path]; ok && k.Size == info.Size() && k.ModTime == modTime {
			return nil
		}
		song, err := probeSong(ctx, ffprobe, ffmpeg, dir, path, mime, info)
		if err != nil {
			slog.Warn("library: skipping file", "path", path, "err", err)
			return nil
		}
		song.ModTime = modTime
		if err := index.PutSong(ctx, db, song); err != nil {
			return err
		}
		indexed++
		return nil
	})
	if err != nil {
		return indexed, err
	}
	for path, k := range known {
		if !seen[path] {
			if err := index.DeleteSong(ctx, db, k.ID); err != nil {
				return indexed, err
			}
		}
	}
	return indexed, nil
}

func probeSong(ctx context.Context, ffprobe, ffmpeg, dir, path, mime string, info fs.FileInfo) (index.Song, error) {
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-print_format", "json",
		"-show_entries", "format=duration:format_tags:stream_tags", path).Output()
	if err != nil {
		return index.Song{}, fmt.Errorf("ffprobe: %w", err)
	}
	tags, durationMs, err := parseProbe(out)
	if err != nil {
		return index.Song{}, err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return index.Song{}, err
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return index.Song{}, err
	}
	rel = filepath.ToSlash(rel)
	title, artist := tags["title"], tags["artist"]
	if title == "" {
		title, artist = titleFromName(filepath.Base(path), artist)
	}
	if artist == "" {
		artist = "Unknown artist"
	}
	text, err := songLyrics(path, tags)
	if err != nil {
		return index.Song{}, err
	}
	doc := lyrics.Parse(text, durationMs)
	source := "local_folder"
	if lyrics.IsUltraStar(text) {
		// An UltraStar song names itself; its notes are the lyrics.
		header, _ := lyrics.ParseUltraStar(text)
		title, artist = cmp.Or(header["TITLE"], title), cmp.Or(header["ARTIST"], artist)
		source = "legacy_ultrastar"
	}
	var gain *float64
	if ffmpeg != "" {
		if gain, err = loudnessGainDb(ctx, ffmpeg, path); err != nil {
			slog.Warn("library: loudness not measured", "path", path, "err", err)
		}
	}
	m := Manifest{
		SchemaVersion: 1,
		ID:            songID(rel),
		Title:         title,
		Artist:        artist,
		Album:         tags["album"],
		DurationMs:    durationMs,
		LufsGainDb:    gain,
		DuetMode:      "solo",
		Singers:       []Singer{{ID: "A", Label: "Singer A", ColorSlot: 0}},
		Capabilities:  Capabilities{HasWordSync: doc != nil && doc.TimingGranularity == "word"},
		Assets:        map[string]Asset{},
		Source:        Source{Type: source, Reference: rel, ImportedAt: time.Now().UTC().Format(time.RFC3339)},
	}
	if doc != nil && slices.ContainsFunc(doc.Lines, func(l lyrics.Line) bool { return l.Singer == "B" }) {
		m.DuetMode = "duet"
		m.Singers = append(m.Singers, Singer{ID: "B", Label: "Singer B", ColorSlot: 1})
	}
	file := Asset{Path: filepath.Base(path), MimeType: mime, SizeBytes: info.Size(), SHA256: sum}
	if _, video, _ := MediaType(path); video {
		m.Assets["video"] = file
		m.Capabilities.HasVideo = true
		// shortcut: a guess from the name; the host flips it with the "Video has lyrics" switch.
		m.Capabilities.VideoHasBurnedLyrics = strings.Contains(strings.ToLower(filepath.Base(path)), "karaoke")
	} else {
		m.Assets["baseAudio"] = file
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		return index.Song{}, err
	}
	return index.Song{
		ID: m.ID, Path: path, Size: info.Size(), ModTime: info.ModTime().UnixNano(),
		Title: m.Title, Artist: m.Artist, Album: m.Album, Manifest: manifest,
		Lyrics: text, LyricsWords: doc.Words(),
	}, nil
}

// songLyrics returns the text of the song's lyrics sidecar, else lyrics embedded in its tags
// (ID3 USLT as ffmpeg's lyrics-<lang>, Vorbis LYRICS or UNSYNCEDLYRICS, MP4 ©lyr), else "".
// shortcut: ffmpeg does not read ID3 SYLT (synced) frames; many taggers write LRC into USLT.
func songLyrics(path string, tags map[string]string) (string, error) {
	if sidecar, ok := Sidecar(path); ok {
		b, err := os.ReadFile(sidecar) //nolint:gosec // beside a file in the configured library folder
		return string(b), err
	}
	for k, v := range tags {
		if strings.HasPrefix(k, "lyrics") || k == "unsyncedlyrics" {
			return v, nil
		}
	}
	return "", nil
}

// ExtractAudio writes the first audio track of a video to dst (an .m4a), unless dst exists. The
// track is copied as it is when the MP4 container takes its codec, else encoded to AAC. A
// partial file never lands at dst, so concurrent calls for one video are safe.
func ExtractAudio(ctx context.Context, video, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("ffmpeg not found: install it to play video songs")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "extract-*.m4a")
	if err != nil {
		return err
	}
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmp.Name()) }()
	extract := func(codec ...string) error {
		args := append([]string{"-v", "error", "-y", "-i", video, "-map", "0:a:0", "-vn"}, codec...)
		out, err := exec.CommandContext(ctx, ffmpeg, append(args, tmp.Name())...).CombinedOutput() //nolint:gosec // our own arguments; paths from the index
		if err != nil {
			return fmt.Errorf("ffmpeg: %w: %s", err, bytes.TrimSpace(out))
		}
		return nil
	}
	if err := extract("-c:a", "copy"); err != nil {
		if err := extract("-c:a", "aac", "-b:a", "192k"); err != nil {
			return err
		}
	}
	return os.Rename(tmp.Name(), dst)
}

// TargetLUFS is the party loudness every song is normalized to (plan §3.4; TARGET_LUFS in
// packages/audio-web).
const TargetLUFS = -14

// maxBoostDb caps the gain for quiet songs: past it, a boost mostly raises the noise floor.
const maxBoostDb = 10

var integratedLUFS = regexp.MustCompile(`I:\s+(-?[\d.]+) LUFS`)

// loudnessGainDb measures a file's integrated loudness (EBU R128) with ffmpeg and returns the gain
// that brings it to TargetLUFS, rounded to 0.1 dB; nil for silence, which has no loudness.
func loudnessGainDb(ctx context.Context, ffmpeg, path string) (*float64, error) {
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-nostats", "-i", path,
		"-map", "0:a:0", "-af", "ebur128=framelog=quiet", "-f", "null", "-").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg: %w", err)
	}
	return parseLoudness(out)
}

// parseLoudness reads the integrated loudness from ffmpeg's ebur128 summary, the last "I:" line.
func parseLoudness(out []byte) (*float64, error) {
	m := integratedLUFS.FindAllSubmatch(out, -1)
	if m == nil {
		return nil, errors.New("no loudness in ffmpeg's output")
	}
	lufs, err := strconv.ParseFloat(string(m[len(m)-1][1]), 64)
	if err != nil || lufs <= -70 { // -70 LUFS is the gate: nothing louder was heard
		return nil, err
	}
	gain := math.Round(min(TargetLUFS-lufs, maxBoostDb)*10) / 10
	return &gain, nil
}

// parseProbe reads ffprobe's JSON: tags with lowercased keys (Vorbis comments are often upper
// case, and Ogg files keep them on the stream) and the duration in ms.
func parseProbe(out []byte) (map[string]string, int64, error) {
	var probe struct {
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Tags map[string]string `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return nil, 0, err
	}
	seconds, err := strconv.ParseFloat(probe.Format.Duration, 64)
	if err != nil || seconds <= 0 {
		return nil, 0, errors.New("no duration: not a playable audio file")
	}
	tags := map[string]string{}
	all := []map[string]string{probe.Format.Tags}
	for _, s := range probe.Streams {
		all = append(all, s.Tags)
	}
	for _, t := range all {
		for k, v := range t {
			if k, v = strings.ToLower(k), strings.TrimSpace(v); tags[k] == "" {
				tags[k] = v
			}
		}
	}
	return tags, int64(seconds * 1000), nil
}

// titleFromName reads "Artist - Title.mp3"; other names become the title as they are.
func titleFromName(name, artist string) (string, string) {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if a, t, ok := strings.Cut(name, " - "); ok && artist == "" {
		return strings.TrimSpace(t), strings.TrimSpace(a)
	}
	return name, artist
}

// songID derives a stable lowercase UUID (version 8) from the file's path in the library, so a
// song keeps its id across rescans and restarts.
func songID(rel string) string {
	b := sha256.Sum256([]byte(rel))
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // path comes from walking the configured library folder
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sidecarTypes are the lyrics files the library reads beside an audio file, richest first.
var sidecarTypes = []string{".lrc", ".ass", ".ssa", ".txt"}

// Sidecar returns the lyrics file next to an audio file, if there is one. An UltraStar song's
// .txt counts when it shares the audio's name.
// shortcut: an UltraStar .txt whose #MP3 names a differently named file is not matched to it.
func Sidecar(audioPath string) (string, bool) {
	base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
	for _, ext := range sidecarTypes {
		if info, err := os.Stat(base + ext); err == nil && !info.IsDir() {
			return base + ext, true
		}
	}
	return "", false
}
