package library

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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

// A .ksong bundle (plan §12) is a folder, or an uncompressed (STORE) zip, named *.ksong with a
// manifest.json at its root. Manifest asset paths are relative to that root.

// IsBundle reports whether path names a .ksong bundle.
func IsBundle(path string) bool { return strings.EqualFold(filepath.Ext(path), ".ksong") }

// IsFolderBundle reports whether path is a .ksong folder bundle, the only kind Encore changes.
func IsFolderBundle(path string) bool {
	info, err := os.Stat(path)
	return IsBundle(path) && err == nil && info.IsDir()
}

// ErrNotFolderBundle means a song is not a .ksong folder bundle, so its files are left alone.
var ErrNotFolderBundle = errors.New("library: the song is not a .ksong folder bundle")

// LineLyrics is a folder bundle's line-timed source lyrics (lyrics.schema.json), kept beside
// lyrics.json, which the ai-separator CLI rewrites word-timed from it.
const LineLyrics = "lyrics.line.json"

// OpenAsset opens a file of a bundle by its manifest path, never reaching outside the bundle.
// Files in a zip must be stored uncompressed, so they stream and seek in place.
func OpenAsset(bundle, name string) (io.ReadSeekCloser, error) {
	info, err := os.Stat(bundle)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return os.OpenInRoot(bundle, name)
	}
	f, err := os.Open(bundle) //nolint:gosec // a bundle in the library folder
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(f, info.Size())
	if err == nil {
		i := slices.IndexFunc(z.File, func(e *zip.File) bool { return e.Name == name })
		switch {
		case i < 0:
			err = fmt.Errorf("%s: %w", name, fs.ErrNotExist)
		case z.File[i].Method != zip.Store:
			err = fmt.Errorf("%s is compressed: .ksong zips store their files", name)
		default:
			var off int64
			if off, err = z.File[i].DataOffset(); err == nil {
				size := int64(z.File[i].UncompressedSize64) //nolint:gosec // stored: as big as the zip, which fits int64
				return struct {
					*io.SectionReader
					io.Closer
				}{io.NewSectionReader(f, off, size), f}, nil
			}
		}
	}
	_ = f.Close()
	return nil, err
}

// maxBundleText bounds what is read of a bundle's manifest and lyrics into memory.
const maxBundleText = 8 << 20

func readAsset(bundle, name string) ([]byte, error) {
	f, err := OpenAsset(bundle, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxBundleText))
}

// manifestID is the id pattern of manifest.schema.json: a ULID or a lowercase UUID.
var manifestID = regexp.MustCompile(`^([0-9A-HJKMNP-TV-Z]{26}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// bundleStamp is what a rescan compares to tell whether a bundle changed: a zip itself, a
// folder's manifest.json.
func bundleStamp(path string) (size, modTime int64, err error) {
	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		info, err = os.Stat(filepath.Join(path, "manifest.json"))
	}
	if err != nil {
		return 0, 0, err
	}
	return info.Size(), info.ModTime().UnixNano(), nil
}

// readBundle reads a bundle's manifest, kept as written, and its lyrics for the index.
func readBundle(path string) (index.Song, error) {
	raw, err := readAsset(path, "manifest.json")
	if err != nil {
		return index.Song{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return index.Song{}, fmt.Errorf("manifest.json: %w", err)
	}
	_, audio := m.Assets["baseAudio"]
	_, video := m.Assets["video"]
	if !manifestID.MatchString(m.ID) || m.Title == "" || m.Artist == "" || m.DurationMs <= 0 || !audio && !video {
		return index.Song{}, errors.New("manifest.json needs an id, title, artist, durationMs and a baseAudio or video asset")
	}
	var text string
	if a, ok := m.Assets["lyrics"]; ok {
		b, err := readAsset(path, a.Path)
		if err != nil {
			return index.Song{}, err
		}
		text = string(b)
	}
	var manifest bytes.Buffer
	if err := json.Compact(&manifest, raw); err != nil {
		return index.Song{}, err
	}
	return index.Song{
		ID: m.ID, Path: path, Title: m.Title, Artist: m.Artist, Album: m.Album, Manifest: manifest.Bytes(),
		Lyrics: text, LyricsWords: lyrics.Parse(text, m.DurationMs).Words(), OwnOffset: IsFolderBundle(path),
	}, nil
}

// IndexBundle reads one bundle into the index, as a scan of its folder would, and returns the
// song's id.
func IndexBundle(ctx context.Context, db *sql.DB, path string) (string, error) {
	size, modTime, err := bundleStamp(path)
	if err != nil {
		return "", err
	}
	song, err := readBundle(path)
	if err != nil {
		return "", err
	}
	song.Size, song.ModTime = size, modTime
	return song.ID, index.PutSong(ctx, db, song)
}

// NewSong is a song to save into the library, e.g. an online track.
type NewSong struct {
	Title, Artist string
	DurationMs    int64
	// Source is where the song came from (an online video's URL); the song's id derives from it.
	Source string
	// Audio is the audio file to copy in, of a type in AudioTypes.
	Audio string
	// Video, when set, is a muted video (.mp4) to copy in beside the audio.
	Video string
	// BurnedLyrics says the video shows the lyrics itself, as karaoke videos do.
	BurnedLyrics bool
	// Lyrics are optional; LyricsSource names the record they came from, when both its fields are set.
	Lyrics       *lyrics.Lyrics
	LyricsSource LyricsSource
	// Duet makes the song a duet of singers A and B.
	Duet bool
	// Album, Year and Genres are optional; the manifest's decade follows from Year.
	Album  string
	Year   int
	Genres []string
}

// SaveBundle writes s into dir as the bundle folder <name>.ksong, in the layout the ai-separator
// CLI reads (manifest.json, audio, video.mp4, lyrics.json; tools/ai-separator/README.md), and
// returns its path. It writes under a hidden name and renames the folder once complete, so a scan
// never sees half a bundle; a bundle already at that path is kept as it is.
func SaveBundle(ctx context.Context, dir, name string, s NewSong) (string, error) {
	dir, err := filepath.Abs(dir) // as Scan indexes paths, or the next scan drops the song
	if err != nil {
		return "", err
	}
	final := filepath.Join(dir, safeName(name)+".ksong")
	if _, err := os.Stat(final); err == nil {
		return final, nil
	}
	mime, ok := AudioTypes[strings.ToLower(filepath.Ext(s.Audio))]
	if !ok {
		return "", fmt.Errorf("%s is not an audio file", s.Audio)
	}
	tmp, err := os.MkdirTemp(dir, ".saving-*") // hidden: scans skip it
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // gone already once renamed
	// Readable like the rest of the music folder, e.g. by the ai-separator CLI's own user.
	if err := os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // a music folder, not a secret
		return "", err
	}
	m := Manifest{
		SchemaVersion: 1,
		ID:            songID(s.Source),
		Title:         s.Title,
		Artist:        s.Artist,
		Album:         s.Album,
		Genres:        s.Genres,
		DurationMs:    s.DurationMs,
		DuetMode:      "solo",
		Singers:       []Singer{{ID: "A", Label: "Singer A", ColorSlot: 0}},
		Assets:        map[string]Asset{},
		Source:        Source{Type: "external_adapter", Reference: s.Source, ImportedAt: time.Now().UTC().Format(time.RFC3339)},
	}
	m.Year, m.Decade = yearOf(strconv.Itoa(s.Year))
	if s.Duet {
		m.DuetMode = "duet"
		m.Singers = append(m.Singers, Singer{ID: "B", Label: "Singer B", ColorSlot: 1})
	}
	if s.LyricsSource.Provider != "" && s.LyricsSource.ID != "" { // the schema wants both
		m.Source.Lyrics = &s.LyricsSource
	}
	if m.Assets["baseAudio"], err = copyAsset(s.Audio, tmp, "audio"+strings.ToLower(filepath.Ext(s.Audio)), mime); err != nil {
		return "", err
	}
	if s.Video != "" {
		if m.Assets["video"], err = copyAsset(s.Video, tmp, "video.mp4", "video/mp4"); err != nil {
			return "", err
		}
		m.Capabilities.HasVideo, m.Capabilities.VideoHasBurnedLyrics = true, s.BurnedLyrics
	}
	if s.Lyrics != nil {
		b, err := json.Marshal(s.Lyrics)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(tmp, "lyrics.json"), b, 0o644); err != nil { //nolint:gosec // as above
			return "", err
		}
		// The ai-separator CLI aligns from this copy, so rewriting lyrics.json never loses the source.
		if s.Lyrics.TimingGranularity == "line" {
			if err := os.WriteFile(filepath.Join(tmp, LineLyrics), b, 0o644); err != nil { //nolint:gosec // as above
				return "", err
			}
		}
		sum := sha256.Sum256(b)
		m.Assets["lyrics"] = Asset{Path: "lyrics.json", MimeType: "application/json", SizeBytes: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}
		m.Capabilities.HasWordSync = s.Lyrics.TimingGranularity == "word"
	}
	if ffmpeg, err := exec.LookPath("ffmpeg"); err == nil {
		m.LufsGainDb, _ = loudnessGainDb(ctx, ffmpeg, s.Audio) // unmeasured plays unnormalized
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), b, 0o644); err != nil { //nolint:gosec // as above
		return "", err
	}
	if err := ctx.Err(); err != nil { // cancelled meanwhile: no bundle, rather than one nothing links
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		if _, statErr := os.Stat(final); statErr == nil {
			return final, nil // saved meanwhile by another request
		}
		return "", err
	}
	return final, nil
}

// copyAsset copies src into dir as name and describes it as a manifest asset.
func copyAsset(src, dir, name, mime string) (Asset, error) {
	in, err := os.Open(src) //nolint:gosec // our own download
	if err != nil {
		return Asset{}, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // a fixed name in our temporary folder, readable as above
	if err != nil {
		return Asset{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err = errors.Join(err, out.Close()); err != nil {
		return Asset{}, err
	}
	return Asset{Path: name, MimeType: mime, SizeBytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// unsafeName matches what file systems refuse in a name (Windows' list, the strictest).
var unsafeName = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)

// safeName makes a song name usable as a file name on any system.
func safeName(name string) string {
	name = strings.Join(strings.Fields(unsafeName.ReplaceAllString(name, " ")), " ")
	if len(name) > 120 {
		name = strings.ToValidUTF8(name[:120], "")
	}
	if name = strings.Trim(name, ". "); name == "" {
		return "Song"
	}
	return name
}

// Trash moves a song's folder bundle into .encore-trash in its folder (hidden, so Scan skips it),
// as <name>-<unix nanoseconds>.ksong (a replace may trash a bundle of the same name twice in a
// second), and removes its index row; sql.ErrNoRows for an unknown song.
func Trash(ctx context.Context, db *sql.DB, songID string) error {
	song, err := index.GetSong(ctx, db, songID)
	if err != nil {
		return err
	}
	if !IsFolderBundle(song.Path) {
		return ErrNotFolderBundle
	}
	trash := filepath.Join(filepath.Dir(song.Path), ".encore-trash")
	if err := os.MkdirAll(trash, 0o750); err != nil {
		return err
	}
	name := filepath.Base(song.Path)
	ext := filepath.Ext(name)
	if err := os.Rename(song.Path, filepath.Join(trash, fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), time.Now().UnixNano(), ext))); err != nil {
		return err
	}
	return index.DeleteSong(ctx, db, songID)
}

// SetLyricOffset saves a song's lyric nudge into its index row and, for a folder bundle, its
// manifest.json, so it outlives the index; it returns the indexed manifest, or sql.ErrNoRows for
// an unknown song.
func SetLyricOffset(ctx context.Context, db *sql.DB, songID string, ms int64) ([]byte, error) {
	song, err := index.GetSong(ctx, db, songID)
	if err != nil {
		return nil, err
	}
	if IsFolderBundle(song.Path) {
		if err := EditManifest(song.Path, func(m map[string]json.RawMessage) error {
			m["lyricOffsetMs"] = json.RawMessage(strconv.FormatInt(ms, 10))
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return index.SetLyricOffset(ctx, db, songID, ms)
}

// UpdateManifest sets top-level fields of a song's folder bundle manifest.json (a nil value
// removes one), indexes the bundle again and returns the indexed manifest; ErrNotFolderBundle for
// any other song, sql.ErrNoRows for an unknown one. Set the nudge with SetLyricOffset: the index
// keeps its own.
func UpdateManifest(ctx context.Context, db *sql.DB, songID string, fields map[string]any) ([]byte, error) {
	song, err := index.GetSong(ctx, db, songID)
	if err != nil {
		return nil, err
	}
	if !IsFolderBundle(song.Path) {
		return nil, ErrNotFolderBundle
	}
	if err := EditManifest(song.Path, func(m map[string]json.RawMessage) error {
		for k, v := range fields {
			if v == nil {
				delete(m, k)
				continue
			}
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			m[k] = b
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if _, err := IndexBundle(ctx, db, song.Path); err != nil {
		return nil, err
	}
	song, err = index.GetSong(ctx, db, songID)
	return song.Manifest, err
}

// ReplaceFile replaces a file of a bundle atomically, so the ai-separator CLI or a scan never reads half
// of it.
func ReplaceFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".writing-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone already once renamed
	_, err = f.Write(b)
	if err = errors.Join(err, f.Chmod(0o644), f.Close()); err != nil { // readable like the rest of the bundle
		return err
	}
	return os.Rename(f.Name(), path)
}

// manifestMu serializes EditManifest, so two edits of one manifest (a job's merge and the user's
// review) never drop each other's fields.
var manifestMu sync.Mutex

// EditManifest rewrites a folder bundle's manifest.json through edit, which changes its top-level
// fields in place; every field it leaves alone is kept as written, unknown ones included. The new
// file is written beside the old one and renamed over it, so a scan never reads half a manifest.
func EditManifest(bundle string, edit func(m map[string]json.RawMessage) error) error {
	manifestMu.Lock()
	defer manifestMu.Unlock()
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("manifest.json") // a root never follows a link out of the bundle
	if err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("manifest.json: %w", err)
	}
	if m == nil {
		return errors.New("manifest.json is not an object")
	}
	if err := edit(m); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(bundle, ".manifest-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone already once renamed
	_, err = f.Write(b)
	if err = errors.Join(err, f.Chmod(0o644), f.Close()); err != nil { // readable like the rest of the bundle
		return err
	}
	return os.Rename(f.Name(), filepath.Join(bundle, "manifest.json"))
}
