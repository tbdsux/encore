package index

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Song is one library audio file and the manifest GET /songs/{id} serves for it.
type Song struct {
	ID                   string
	Path                 string // absolute path of the audio file
	Size                 int64
	ModTime              int64 // unix nanoseconds, to skip unchanged files on rescans
	Title, Artist, Album string
	Manifest             []byte // JSON, manifest.schema.json
	Lyrics               string // lyrics found at scan (sidecar file or embedded tag), as written
	LyricsWords          string // their sung words, for lyric-snippet search
	// OwnOffset: Manifest's lyricOffsetMs is the song's nudge (a folder bundle's manifest.json,
	// where library.SetLyricOffset saves it and the ai-separator CLI clears it once baked in), so a
	// rescan takes it rather than keeping the index's.
	OwnOffset bool
}

// Stamp is what a rescan compares to tell whether a file changed.
type Stamp struct {
	ID            string
	Size, ModTime int64
}

// PutSong adds or replaces a song and its search entry.
func PutSong(ctx context.Context, db *sql.DB, s Song) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// A saved lyric nudge is the user's, not the file's: it outlives rescans of a changed file.
	var offset sql.NullInt64
	if !s.OwnOffset {
		if err := tx.QueryRowContext(ctx, `SELECT json_extract(manifest, '$.lyricOffsetMs') FROM songs WHERE id = ? OR path = ? LIMIT 1`,
			s.ID, s.Path).Scan(&offset); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	// A file that changed at the same path keeps its id; drop any row for either first.
	if _, err := tx.ExecContext(ctx, `DELETE FROM songs_fts WHERE id IN (SELECT id FROM songs WHERE id = ? OR path = ?)`, s.ID, s.Path); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM songs WHERE id = ? OR path = ?`, s.ID, s.Path); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO songs (id, path, size, mod_time, title, artist, album, manifest, lyrics) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Path, s.Size, s.ModTime, s.Title, s.Artist, s.Album, string(s.Manifest), s.Lyrics); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO songs_fts (id, title, artist, album, lyrics) VALUES (?, ?, ?, ?, ?)`,
		s.ID, s.Title, s.Artist, s.Album, s.LyricsWords); err != nil {
		return err
	}
	if offset.Int64 != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE songs SET manifest = json_set(manifest, '$.lyricOffsetMs', ?) WHERE id = ?`, offset.Int64, s.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetLyricOffset saves a song's lyric timing nudge into its manifest and returns the manifest,
// or sql.ErrNoRows.
func SetLyricOffset(ctx context.Context, db *sql.DB, id string, ms int64) ([]byte, error) {
	var manifest []byte
	err := db.QueryRowContext(ctx, `UPDATE songs SET manifest = json_set(manifest, '$.lyricOffsetMs', ?) WHERE id = ? RETURNING manifest`,
		ms, id).Scan(&manifest)
	return manifest, err
}

// DeleteSong removes a song and its search entry.
func DeleteSong(ctx context.Context, db *sql.DB, id string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM songs_fts WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM songs WHERE id = ?`, id)
	return err
}

// SongStamps returns every indexed file, keyed by path.
func SongStamps(ctx context.Context, db *sql.DB) (map[string]Stamp, error) {
	rows, err := db.QueryContext(ctx, `SELECT path, id, size, mod_time FROM songs`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	stamps := map[string]Stamp{}
	for rows.Next() {
		var path string
		var s Stamp
		if err := rows.Scan(&path, &s.ID, &s.Size, &s.ModTime); err != nil {
			return nil, err
		}
		stamps[path] = s
	}
	return stamps, rows.Err()
}

// GetSong returns one song's ID, Path, Manifest and Lyrics, or sql.ErrNoRows.
func GetSong(ctx context.Context, db *sql.DB, id string) (Song, error) {
	s := Song{ID: id}
	err := db.QueryRowContext(ctx, `SELECT path, manifest, lyrics FROM songs WHERE id = ?`, id).Scan(&s.Path, &s.Manifest, &s.Lyrics)
	return s, err
}

// SongBySource returns the id of a song whose manifest source.reference is reference (a saved
// upload's URL), or sql.ErrNoRows.
// shortcut: reads every manifest, fine for some ten thousand songs; add an expression index past that.
func SongBySource(ctx context.Context, db *sql.DB, reference string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM songs WHERE json_extract(manifest, '$.source.reference') = ? LIMIT 1`, reference).Scan(&id)
	return id, err
}

// negativeLyricsTTL is how long a lookup that found no lyrics is trusted: LRCLIB keeps growing.
const negativeLyricsTTL = 7 * 24 * time.Hour

// CachedLyrics returns the lyrics an online lookup stored under key ("" when it found none), and
// whether there is a fresh answer at all.
func CachedLyrics(ctx context.Context, db *sql.DB, key string) (string, bool, error) {
	var lyrics string
	err := db.QueryRowContext(ctx, `SELECT lyrics FROM lyrics_cache WHERE key = ? AND (lyrics != '' OR fetched_at > ?)`,
		key, time.Now().Add(-negativeLyricsTTL).Unix()).Scan(&lyrics)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return lyrics, err == nil, err
}

// CacheLyrics stores an online lookup's answer, "" for none.
func CacheLyrics(ctx context.Context, db *sql.DB, key, lyrics string) error {
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO lyrics_cache (key, lyrics, fetched_at) VALUES (?, ?, ?)`,
		key, lyrics, time.Now().Unix())
	return err
}

// Filter narrows a search to songs whose manifest has a genre (any case), a decade ("1990s") or,
// with Duet, more than one singer. Zero fields match every song.
type Filter struct {
	Genre, Decade string
	Duet          bool
}

// sql returns the filter as a condition on songs s, with its arguments.
func (f Filter) sql() (string, []any) {
	conds, args := []string{"1"}, []any{}
	if f.Genre != "" {
		conds = append(conds, `EXISTS (SELECT 1 FROM json_each(s.manifest, '$.genres') WHERE value = ? COLLATE NOCASE)`)
		args = append(args, f.Genre)
	}
	if f.Decade != "" {
		conds = append(conds, `json_extract(s.manifest, '$.decade') = ?`)
		args = append(args, f.Decade)
	}
	if f.Duet {
		conds = append(conds, `json_extract(s.manifest, '$.duetMode') != 'solo'`)
	}
	return strings.Join(conds, " AND "), args
}

// SearchSongs returns the manifests of songs that pass f and whose title, artist, album or lyrics
// have every word of q as a word prefix, best match first (title and artist weigh most). When none
// has, it returns the songs whose title and artist are close to q despite typos. An empty q lists
// the songs by artist and title.
func SearchSongs(ctx context.Context, db *sql.DB, q string, f Filter, limit int) ([][]byte, error) {
	cond, args := f.sql()
	var rows *sql.Rows
	var err error
	if match := ftsQuery(q); match == "" {
		rows, err = db.QueryContext(ctx,
			`SELECT manifest FROM songs s WHERE `+cond+` ORDER BY artist COLLATE NOCASE, title COLLATE NOCASE LIMIT ?`, //nolint:gosec // cond is fixed SQL, values are arguments
			append(args, limit)...)
	} else {
		const matching = `SELECT s.manifest FROM songs_fts JOIN songs s ON s.id = songs_fts.id WHERE songs_fts MATCH ? AND `
		// bm25 weights follow the columns: id, title, artist, album, lyrics.
		rows, err = db.QueryContext(ctx, matching+cond+` ORDER BY bm25(songs_fts, 0, 10, 8, 4, 1) LIMIT ?`, //nolint:gosec // as above
			append(append([]any{match}, args...), limit)...)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	manifests := [][]byte{}
	for rows.Next() {
		var m []byte
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		manifests = append(manifests, m)
	}
	if err := rows.Err(); err != nil || len(manifests) > 0 || strings.TrimSpace(q) == "" {
		return manifests, err
	}
	_ = rows.Close()
	return closeSongs(ctx, db, q, f, limit)
}

// minSimilarity is the share of the query's trigrams a title and artist must have to count as a
// typo away from it.
const minSimilarity = 0.5

// closeSongs returns up to limit manifests of songs whose title and artist share most of q's
// trigrams, closest first: "bohemain rapsody" finds Bohemian Rhapsody.
// shortcut: compares q with every song's title and artist, fine for some ten thousand songs; move
// candidates to an FTS5 trigram table past that.
func closeSongs(ctx context.Context, db *sql.DB, q string, f Filter, limit int) ([][]byte, error) {
	manifests := [][]byte{}
	want := trigrams(q)
	if len(want) == 0 {
		return manifests, nil
	}
	cond, args := f.sql()
	rows, err := db.QueryContext(ctx, `SELECT id, title, artist FROM songs s WHERE `+cond, args...) //nolint:gosec // cond is fixed SQL, values are arguments
	if err != nil {
		return nil, err
	}
	type match struct {
		id    string
		score float64
	}
	var matches []match
	for rows.Next() {
		var id, title, artist string
		if err := rows.Scan(&id, &title, &artist); err != nil {
			_ = rows.Close()
			return nil, err
		}
		have := trigrams(title + " " + artist)
		shared := 0
		for g := range want {
			if have[g] {
				shared++
			}
		}
		if score := float64(shared) / float64(len(want)); score >= minSimilarity {
			matches = append(matches, match{id, score})
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	for _, m := range matches[:min(limit, len(matches))] {
		s, err := GetSong(ctx, db, m.id)
		if err != nil {
			return nil, err
		}
		manifests = append(manifests, s.Manifest)
	}
	return manifests, nil
}

// trigrams returns the three-letter pieces of each word of s, lower-cased and padded as pg_trgm
// pads them ("  ab", " abc", "bc "), so short words and word starts count too.
func trigrams(s string) map[string]bool {
	grams := map[string]bool{}
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		r := []rune("  " + w + " ")
		for i := 0; i+3 <= len(r); i++ {
			grams[string(r[i:i+3])] = true
		}
	}
	return grams
}

// ftsQuery turns user input into an FTS5 query: each word quoted (so FTS syntax in it is
// literal) and matched as a prefix.
func ftsQuery(q string) string {
	words := strings.Fields(q)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
	}
	return strings.Join(words, " ")
}
