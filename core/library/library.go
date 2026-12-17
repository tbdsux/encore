package library

import (
	"archive/zip"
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
	"sync"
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
	Year          int              `json:"year,omitempty"`
	Decade        string           `json:"decade,omitempty"`
	Genres        []string         `json:"genres,omitempty"`
	DurationMs    int64            `json:"durationMs"`
	LufsGainDb    *float64         `json:"lufsGainDb,omitempty"`
	LyricOffsetMs int              `json:"lyricOffsetMs"`
	DuetMode      string           `json:"duetMode"`
	Singers       []Singer         `json:"singers"`
	Capabilities  Capabilities     `json:"capabilities"`
	Assets        map[string]Asset `json:"assets"`
	Source        Source           `json:"source"`
	Alignment     *Alignment       `json:"alignment,omitempty"`
	Reviewed      bool             `json:"reviewed,omitempty"`
	Warnings      []string         `json:"warnings,omitempty"`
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

// Alignment says how many lyric lines ksong tried to word-align and how many it kept, and how far
// it moved the whole record first.
type Alignment struct {
	Lines   int `json:"lines"`
	Aligned int `json:"aligned"`
	ShiftMs int `json:"shiftMs,omitempty"`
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
	Type       string        `json:"type"`
	Reference  string        `json:"reference,omitempty"`
	Lyrics     *LyricsSource `json:"lyrics,omitempty"`
	ImportedAt string        `json:"importedAt,omitempty"`
}

// LyricsSource is the record a song's lyrics came from, e.g. {"lrclib", "123"}.
type LyricsSource struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// ErrFolderOffline means the music folder is not reachable (Reachable), e.g. its drive is
// unplugged.
var ErrFolderOffline = errors.New("library: the music folder is not connected")

// Reachable reports whether the music folder dir is there to read: it exists, is a folder, and
// has something in it unless the index holds no song under it. An empty folder the index has songs
// in is more likely a mount point without its drive than a library emptied on purpose.
// shortcut: a library emptied by hand stays unreachable, its songs listed, until a file is put in
// it; offer to forget its songs if users run into that.
func Reachable(ctx context.Context, db *sql.DB, dir string) bool {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	f, err := os.Open(dir) //nolint:gosec // the configured music folder
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(1) // fails on a file; io.EOF when empty
	if len(names) > 0 {
		return true
	}
	if !errors.Is(err, io.EOF) {
		return false
	}
	var held bool
	// The paths under dir sort between dir+separator and dir+(the character after it).
	err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM songs WHERE path > ? AND path < ?)`,
		dir+string(filepath.Separator), dir+string(filepath.Separator+1)).Scan(&held)
	return err == nil && !held
}

// staleSave is how old a .saving-* folder must be to be left by a save that crashed (ksong writes
// a bundle under that hidden name, then renames it) rather than one in progress.
const staleSave = time.Hour

// Scan indexes every audio and video file, every MP3+G song in a zip (zipSongs) and every .ksong
// bundle under dir, one music folder: new and changed ones are read (files probed with ffprobe)
// and stored, ones under dir that are gone are removed; other folders' songs are left alone.
// Unchanged files and zips are skipped, so rescans are cheap; a lyrics sidecar added or edited
// beside a file counts as a change, and a bundle changes with its manifest. A bundle moved within
// dir keeps its row (and lyric offset); a second bundle with a song id indexed at another path
// that is still there (a copy, in this folder or another) is skipped. A folder that is not
// Reachable changes nothing: Scan returns ErrFolderOffline. Folders crashed saves left in dir are
// removed.
// shortcut: one file at a time; add a worker pool when libraries get big.
func Scan(ctx context.Context, db *sql.DB, dir string) (indexed int, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	if !Reachable(ctx, db, dir) {
		return 0, ErrFolderOffline
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, errors.New("ffprobe not found: install ffmpeg to scan a music folder")
	}
	ffmpeg, _ := exec.LookPath("ffmpeg") // without it songs play unnormalized
	known, err := index.SongStamps(ctx, db)
	if err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	added := map[string]bool{}                   // ids put this scan: a moved bundle's old path must not delete it
	ultraStars := map[string]map[string]string{} // each folder's, read once a scan
	zipped := map[string][]string{}              // the songs indexed in each zip, so unchanged zips go unopened
	for path := range known {
		for i := range len(path) {
			if path[i] == filepath.Separator && i >= 4 && strings.EqualFold(path[i-4:i], ".zip") {
				zipped[path[:i]] = append(zipped[path[:i]], path)
			}
		}
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if strings.HasPrefix(d.Name(), ".") && path != dir {
			if d.IsDir() {
				sweep(dir, path, d)
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".zip") {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size, modTime := info.Size(), info.ModTime().UnixNano()
			if old := zipped[path]; len(old) > 0 && known[old[0]].Size == size && known[old[0]].ModTime == modTime &&
				!slices.ContainsFunc(old, func(p string) bool { return known[p].ID != songID(p) }) {
				for _, p := range old {
					seen[p] = true
				}
				return nil
			}
			songs, err := zipSongs(ctx, ffprobe, ffmpeg, dir, path)
			if err != nil {
				slog.Warn("library: skipping zip", "path", path, "err", err)
			}
			for _, song := range songs {
				song.Size, song.ModTime = size, modTime
				if err := index.PutSong(ctx, db, song); err != nil {
					return err
				}
				seen[song.Path], added[song.ID] = true, true
				indexed++
			}
			return nil
		}
		bundle := IsBundle(path)
		mime, _, ok := MediaType(path)
		if !bundle && (d.IsDir() || !ok) {
			return nil
		}
		var skip error // a bundle folder is read as one song, not walked into
		if d.IsDir() {
			skip = filepath.SkipDir
		}
		var size, modTime int64
		if bundle {
			if size, modTime, err = bundleStamp(path); err != nil {
				slog.Warn("library: skipping bundle", "path", path, "err", err)
				return skip
			}
		} else {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size, modTime = info.Size(), info.ModTime().UnixNano()
			lrc, _ := sidecar(path, ultraStars)
			cdg, _ := cdgOf(path)
			for _, extra := range []string{lrc, cdg} {
				if s, err := os.Stat(extra); extra != "" && err == nil {
					modTime = max(modTime, s.ModTime().UnixNano())
				}
			}
		}
		seen[path] = true
		// A file indexed before song ids came from the whole path is read again, keeping its nudge.
		if k, ok := known[path]; ok && k.Size == size && k.ModTime == modTime && (bundle || k.ID == songID(path)) {
			return skip
		}
		var song index.Song
		if bundle {
			song, err = readBundle(path)
		} else {
			song, err = probeSong(ctx, ffprobe, ffmpeg, dir, path, path, mime, size)
		}
		if err != nil {
			slog.Warn("library: skipping file", "path", path, "err", err)
			return skip
		}
		if bundle && indexedElsewhere(ctx, db, path, song.ID) {
			delete(seen, path) // a song indexed at this path before, which it no longer holds, goes
			return skip
		}
		song.Size, song.ModTime = size, modTime
		if err := index.PutSong(ctx, db, song); err != nil {
			return err
		}
		added[song.ID] = true
		indexed++
		return skip
	})
	if err != nil {
		return indexed, err
	}
	// A folder that held songs and is now empty is more likely an unmounted drive than a deleted
	// library: its songs stay until files show up again.
	for path, k := range known {
		if len(seen) > 0 && !seen[path] && !added[k.ID] && strings.HasPrefix(path, dir+string(filepath.Separator)) {
			if err := index.DeleteSong(ctx, db, k.ID); err != nil {
				return indexed, err
			}
		}
	}
	return indexed, nil
}

// duplicates are the bundles Scan skipped for indexedElsewhere, so each is logged once.
var duplicates sync.Map

// indexedElsewhere reports whether a bundle's song id is indexed at another path that is still
// there, as with a bundle copied within its folder or to another music folder: indexing both
// would flip the song between them each scan. The same folder under another name (a rename that
// changes only case, on a case-insensitive disk) does not count.
func indexedElsewhere(ctx context.Context, db *sql.DB, path, id string) bool {
	other, err := index.GetSong(ctx, db, id)
	if err != nil || other.Path == path {
		return false
	}
	held, err := os.Stat(other.Path)
	if err != nil {
		return false
	}
	if here, err := os.Stat(path); err == nil && os.SameFile(here, held) {
		return false
	}
	if _, logged := duplicates.LoadOrStore(path, true); !logged {
		slog.Warn("library: skipping a bundle whose song id is another bundle's", "path", path, "other", other.Path)
	}
	return true
}

// sweep removes a folder in dir that a crashed save left.
func sweep(dir, path string, d fs.DirEntry) {
	if filepath.Dir(path) != dir || !strings.HasPrefix(d.Name(), ".saving-") {
		return
	}
	if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > staleSave {
		slog.Info("library: removing a crashed save", "path", path)
		if err := os.RemoveAll(path); err != nil {
			slog.Warn("library: removing a crashed save", "path", path, "err", err)
		}
	}
}

// RescanEvery is how often Watch rescans the music folders.
const RescanEvery = 10 * time.Second

// Watch scans every folder of folders now, then every interval and whenever a folder is added
// or removed, until ctx is done, so songs added, changed or removed show up without a restart.
// Songs under none of the folders (one a host is no longer started with) leave the library
// first. Errors, ErrFolderOffline included, are logged once per folder until they change, and the
// next round tries again.
// shortcut: polling, one stat per file a round (Scan skips unchanged files): fine for some ten
// thousand songs, and network shares often send no file events anyway. Switch to file events
// if rounds get slow.
func Watch(ctx context.Context, db *sql.DB, folders *Folders, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	last := map[string]string{} // each folder's last error
	if paths, err := folders.Paths(ctx); err == nil {
		logOverlaps(paths)
	}
	for {
		paths, err := folders.Paths(ctx)
		if err == nil {
			err = index.DeleteSongsOutside(ctx, db, paths)
		}
		if err != nil && ctx.Err() == nil {
			slog.Error("library folders", "err", err)
			paths = nil
		}
		for _, dir := range paths {
			start := time.Now()
			n, err := Scan(ctx, db, dir)
			switch {
			case err != nil && ctx.Err() == nil && err.Error() != last[dir]:
				slog.Error("library scan", "dir", dir, "err", err)
			case err == nil && n > 0:
				slog.Info("library scanned", "dir", dir, "newOrChanged", n, "took", time.Since(start).Round(time.Millisecond))
			}
			last[dir] = ""
			if err != nil {
				last[dir] = err.Error()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-folders.wake:
		}
	}
}

// probeSong reads the song at path in dir from file: path itself, or a copy taken out of a zip.
func probeSong(ctx context.Context, ffprobe, ffmpeg, dir, path, file, mime string, size int64) (index.Song, error) {
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-print_format", "json",
		"-show_entries", "format=duration:format_tags:stream_tags", file).Output()
	if err != nil {
		return index.Song{}, fmt.Errorf("ffprobe: %w", err)
	}
	tags, durationMs, err := parseProbe(out)
	if err != nil {
		return index.Song{}, err
	}
	sum, err := fileSHA256(file)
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
	text, err := songLyrics(file, tags)
	if err != nil {
		return index.Song{}, err
	}
	doc := lyrics.Parse(text, durationMs)
	source := "local_folder"
	if lyrics.IsUltraStar(text) {
		// An UltraStar song names itself; its notes are the lyrics.
		header, _, _ := lyrics.ParseUltraStar(text)
		title, artist = cmp.Or(header["TITLE"], title), cmp.Or(header["ARTIST"], artist)
		source = "legacy_ultrastar"
	}
	var gain *float64
	if ffmpeg != "" {
		if gain, err = loudnessGainDb(ctx, ffmpeg, file); err != nil {
			slog.Warn("library: loudness not measured", "path", path, "err", err)
		}
	}
	m := Manifest{
		SchemaVersion: 1,
		ID:            songID(path),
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
	m.Year, m.Decade = yearOf(cmp.Or(tags["date"], tags["year"], tags["originaldate"]))
	m.Genres = genresOf(tags["genre"])
	if doc != nil && slices.ContainsFunc(doc.Lines, func(l lyrics.Line) bool { return l.Singer == "B" }) {
		m.DuetMode = "duet"
		m.Singers = append(m.Singers, Singer{ID: "B", Label: "Singer B", ColorSlot: 1})
	}
	media := Asset{Path: filepath.Base(path), MimeType: mime, SizeBytes: size, SHA256: sum}
	if _, video, _ := MediaType(path); video {
		m.Assets["video"] = media
		m.Capabilities.HasVideo = true
		// shortcut: a guess from the name; the host flips it with the "Video has lyrics" switch.
		m.Capabilities.VideoHasBurnedLyrics = strings.Contains(strings.ToLower(filepath.Base(path)), "karaoke")
	} else {
		m.Assets["baseAudio"] = media
	}
	if cdg, ok := cdgOf(file); ok && !m.Capabilities.HasVideo {
		info, err := os.Stat(cdg)
		if err != nil {
			return index.Song{}, err
		}
		sum, err := fileSHA256(cdg)
		if err != nil {
			return index.Song{}, err
		}
		// CD+G graphics are the song's (burned-in) lyrics, drawn on the audio clock.
		m.Assets["video"] = Asset{Path: filepath.Base(cdg), MimeType: CDGType, SizeBytes: info.Size(), SHA256: sum}
		m.Capabilities.HasVideo, m.Capabilities.VideoHasBurnedLyrics = true, true
		m.Source.Type = "legacy_cdg"
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		return index.Song{}, err
	}
	return index.Song{
		ID: m.ID, Path: path, Title: m.Title, Artist: m.Artist, Album: m.Album, Manifest: manifest,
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

var leadingYear = regexp.MustCompile(`^\s*(\d{4})`)

// yearOf reads the year a date tag starts with ("1982", "1982-04-08") and its decade ("1980s").
func yearOf(date string) (int, string) {
	m := leadingYear.FindStringSubmatch(date)
	if m == nil {
		return 0, ""
	}
	year, _ := strconv.Atoi(m[1])
	return year, strconv.Itoa(year/10) + "0s"
}

// genresOf splits a genre tag ("Pop/Rock", "J-Pop; Anime") into genres.
func genresOf(tag string) []string {
	var genres []string
	for g := range strings.FieldsFuncSeq(tag, func(r rune) bool { return r == '/' || r == ';' || r == ',' || r == '\x00' }) {
		if g = strings.TrimSpace(g); g != "" {
			genres = append(genres, g)
		}
	}
	return genres
}

// titleFromName reads "Artist - Title.mp3"; other names become the title as they are.
func titleFromName(name, artist string) (string, string) {
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if a, t, ok := strings.Cut(name, " - "); ok && artist == "" {
		return strings.TrimSpace(t), strings.TrimSpace(a)
	}
	return name, artist
}

// songID derives a stable lowercase UUID (version 8) from the file's absolute path, so a song
// keeps its id across rescans and restarts, and two music folders holding the same file names
// keep apart.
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

// CDGType is the MIME type of CD+G graphics, the video of an MP3+CDG karaoke song.
const CDGType = "application/x-cdg"

// cdgOf returns the CD+G graphics file beside an audio file (MP3+CDG karaoke), if there is one.
func cdgOf(audioPath string) (string, bool) {
	base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
	for _, ext := range []string{".cdg", ".CDG"} {
		if info, err := os.Stat(base + ext); err == nil && !info.IsDir() {
			return base + ext, true
		}
	}
	return "", false
}

// maxZipped bounds a file read out of a zip: Open holds it in memory.
const maxZipped = 256 << 20

// zipSongs reads the MP3+G songs in a zip, as karaoke songs and packs ship: each audio file with
// a .cdg of its name is a song, indexed at the zip's path joined with the audio's name (Open
// reads it there).
// shortcut: a zip with no songs is listed again each scan; remember such zips if big folders of
// other zips show up.
func zipSongs(ctx context.Context, ffprobe, ffmpeg, dir, path string) ([]index.Song, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = z.Close() }()
	stem := func(name string) string { return strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name))) }
	cdgs := map[string]*zip.File{}
	for _, f := range z.File {
		if strings.EqualFold(filepath.Ext(f.Name), ".cdg") {
			cdgs[stem(f.Name)] = f
		}
	}
	var tmp string
	var songs []index.Song
	for _, f := range z.File {
		mime, audio := AudioTypes[strings.ToLower(filepath.Ext(f.Name))]
		cdg := cdgs[stem(f.Name)]
		if !audio || cdg == nil || !fs.ValidPath(f.Name) {
			continue
		}
		if tmp == "" {
			if tmp, err = os.MkdirTemp("", "encore-zip-"); err != nil {
				return songs, err
			}
			defer func() { _ = os.RemoveAll(tmp) }()
		}
		file := filepath.Join(tmp, filepath.Base(f.Name))
		song := filepath.Join(path, filepath.FromSlash(f.Name))
		err := errors.Join(unzip(f, file), unzip(cdg, strings.TrimSuffix(file, filepath.Ext(file))+".cdg"))
		if err == nil {
			var s index.Song
			if s, err = probeSong(ctx, ffprobe, ffmpeg, dir, song, file, mime, int64(f.UncompressedSize64)); err == nil { //nolint:gosec // below maxZipped
				songs = append(songs, s)
			}
		}
		if err != nil {
			slog.Warn("library: skipping file", "path", song, "err", err)
		}
	}
	return songs, nil
}

// unzip writes a zip entry to dst.
func unzip(f *zip.File, dst string) error {
	if f.UncompressedSize64 > maxZipped {
		return fmt.Errorf("%s is too big", f.Name)
	}
	r, err := f.Open() // errors past the entry's size and on a bad CRC
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	out, err := os.Create(dst) //nolint:gosec // in our own temp folder
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r) //nolint:gosec // the zip reader stops at the entry size checked above
	return errors.Join(err, out.Close())
}

// Open opens a song's file: a file, or a file in a zip, at the zip's path joined with its name
// as zipSongs indexes it. A zipped file is read into memory, as zip entries are usually
// compressed and so cannot seek.
func Open(path string) (io.ReadSeekCloser, time.Time, error) {
	f, err := os.Open(path) //nolint:gosec // a path from the index
	if err == nil {
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, time.Time{}, err
		}
		return f, info.ModTime(), nil
	}
	archive, ok := zipOf(path)
	if !ok {
		return nil, time.Time{}, err
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = z.Close() }()
	name := filepath.ToSlash(path[len(archive)+1:])
	// The scan names the .cdg after the audio, whatever the case of its extension.
	i := slices.IndexFunc(z.File, func(f *zip.File) bool { return strings.EqualFold(f.Name, name) })
	if i < 0 {
		return nil, time.Time{}, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	}
	e := z.File[i]
	if e.UncompressedSize64 > maxZipped {
		return nil, time.Time{}, fmt.Errorf("%s is too big", path)
	}
	r, err := e.Open()
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, time.Time{}, err
	}
	return inMemory{bytes.NewReader(b)}, e.Modified, nil
}

type inMemory struct{ *bytes.Reader }

func (inMemory) Close() error { return nil }

// zipOf returns the zip file a path reaches into: its first ancestor on disk, if that is a zip.
func zipOf(path string) (string, bool) {
	for p := filepath.Dir(path); p != filepath.Dir(p); p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil {
			return p, info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(p), ".zip")
		}
	}
	return "", false
}

// sidecarTypes are the lyrics files the library reads beside an audio file, richest first.
var sidecarTypes = []string{".lrc", ".ass", ".ssa", ".txt"}

// Sidecar returns the lyrics file of an audio file: one beside it with its name, else an
// UltraStar song (.txt) in its folder whose #MP3 names it.
func Sidecar(audioPath string) (string, bool) {
	return sidecar(audioPath, map[string]map[string]string{})
}

// sidecar is Sidecar with the UltraStar songs of each folder looked up once per ultraStars map.
func sidecar(audioPath string, ultraStars map[string]map[string]string) (string, bool) {
	base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
	for _, ext := range sidecarTypes {
		if info, err := os.Stat(base + ext); err == nil && !info.IsDir() {
			return base + ext, true
		}
	}
	dir := filepath.Dir(audioPath)
	songs, ok := ultraStars[dir]
	if !ok {
		songs = ultraStarSongs(dir)
		ultraStars[dir] = songs
	}
	txt, ok := songs[strings.ToLower(filepath.Base(audioPath))]
	return txt, ok
}

// maxUltraStarTexts bounds the .txt files read in a folder to match songs to their audio.
// shortcut: UltraStar keeps one song per folder, so folders with more .txt files than this
// (lyrics collections) are not searched.
const maxUltraStarTexts = 8

// ultraStarSongs maps the audio files that the UltraStar songs in dir name (#MP3, or #AUDIO in
// format 1.1), lower-cased, to their .txt.
func ultraStarSongs(dir string) map[string]string {
	songs := map[string]string{}
	entries, _ := os.ReadDir(dir) // unreadable: no songs
	var texts []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".txt") {
			texts = append(texts, filepath.Join(dir, e.Name()))
		}
	}
	if len(texts) > maxUltraStarTexts {
		return songs
	}
	for _, path := range texts {
		head, err := readHead(path, 8<<10)
		if err != nil || !lyrics.IsUltraStar(head) {
			continue
		}
		header, _, _ := lyrics.ParseUltraStar(head)
		for _, name := range []string{header["MP3"], header["AUDIO"]} {
			if name != "" {
				songs[strings.ToLower(name)] = path
			}
		}
	}
	return songs
}

// readHead returns up to n bytes from the start of a file.
func readHead(path string, n int64) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a file in the library folder
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, n))
	return string(b), err
}
