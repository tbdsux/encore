package catalog

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/lyrics"
)

// More is a song LRCLIB has synced lyrics for (openapi.yaml#/components/schemas/CatalogMore).
type More struct {
	LrclibID    string `json:"lrclibId"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album,omitempty"`
	DurationMs  int64  `json:"durationMs"`
	HasWordSync bool   `json:"hasWordSync"`
	CatalogID   string `json:"catalogId,omitempty"` // the entry of this song, when it already is one
}

// More returns up to limit LRCLIB songs matching q, for adding to the catalog. Songs that are
// entries already name theirs.
func (c *Catalog) More(ctx context.Context, q string, limit int) ([]More, error) {
	if c.lrclib == nil {
		return nil, ErrNoOnline
	}
	found, err := c.lrclib.SearchAny(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	more, names := make([]More, len(found)), make([][2]string, len(found))
	var ids []string
	for i, r := range found {
		raw, title := recordTitle(r)
		more[i] = More{LrclibID: r.ID, Title: title, Artist: r.ArtistName, Album: r.Album, DurationMs: r.DurationMs, HasWordSync: r.Words != nil}
		names[i] = [2]string{raw, title}
		ids = append(ids, slug(r.ArtistName, raw), slug(r.ArtistName, title))
	}
	known := map[string]bool{}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	if err := c.each(ctx, `SELECT id FROM catalog WHERE id IN (SELECT value FROM json_each(?))`,
		func(r []string) { known[r[0]] = true }, string(list)); err != nil {
		return nil, err
	}
	for i := range more {
		for _, name := range names[i] { // as titled first: a pack title may hold brackets
			if id := slug(more[i].Artist, name); known[id] {
				more[i].CatalogID, more[i].Title = id, name
				break
			}
		}
	}
	return more, nil
}

// recordTitle returns the song name of an LRCLIB record as titled, without a leading artist the
// record credits already, and that cleaned: free-text records are often titled as videos are
// ("Artist - Title", "Title (Official Video)"), so the clean name slugs as the pack entry of the
// song does, unless the pack's own title holds brackets ("Song (Subtitle)"), which the raw one
// keeps. What marks another recording, as "(Live)", stays in both.
// shortcut: only " - " parts the artist off; take en and em dashes too if LRCLIB titles have them.
func recordTitle(r lyrics.Record) (raw, clean string) {
	clean = r.TrackName
	if c := lyrics.CleanTitle(clean); c != "" && !altered(clean, c) {
		clean = c
	}
	return withoutArtist(r.TrackName, r.ArtistName), withoutArtist(clean, r.ArtistName)
}

// withoutArtist drops a leading "<artist> - " from a title.
func withoutArtist(title, artist string) string {
	if a, rest, ok := strings.Cut(title, " - "); ok && rest != "" && strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(artist)) {
		return rest
	}
	return title
}

// language matches the entry languages the API allows (ISO 639-1).
var language = regexp.MustCompile(`^[a-z]{2}$`)

// AddUser adds an LRCLIB record to the catalog as a user entry (pack mine) and queues its fetch.
// It reports whether the entry is new; an existing one is returned as it is. A record LRCLIB does
// not have, or has without synced lyrics, is ErrNotFound.
func (c *Catalog) AddUser(ctx context.Context, lrclibID string) (Entry, bool, error) {
	if _, err := c.folder(); err != nil {
		return Entry{}, false, err
	}
	r, err := c.lrclib.Record(ctx, lrclibID)
	raw, title := recordTitle(r)
	if errors.Is(err, lyrics.ErrNoSyncedLyrics) || err == nil && (title == "" || r.ArtistName == "") {
		return Entry{}, false, ErrNotFound
	}
	if err != nil {
		return Entry{}, false, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	d := stored{Genres: []string{}, Packs: []string{minePack}, LrclibID: r.ID}
	if l := strings.ToLower(r.Language); language.MatchString(l) {
		d.Language = l
	}
	entry, err := json.Marshal(d)
	if err != nil {
		return Entry{}, false, err
	}
	id := slug(r.ArtistName, title)
	if raw != title {
		var known bool
		if err := c.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM catalog WHERE id = ?)`, slug(r.ArtistName, raw)).Scan(&known); err != nil {
			return Entry{}, false, err
		}
		if known { // the pack entry, titled with its brackets
			id, title = slug(r.ArtistName, raw), raw
		}
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry, user) VALUES (?, ?, ?, ?, 1) ON CONFLICT (id) DO NOTHING`,
		id, title, r.ArtistName, string(entry))
	if err != nil {
		return Entry{}, false, err
	}
	added, err := res.RowsAffected()
	if err != nil {
		return Entry{}, false, err
	}
	if added > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_fts (id, title, artist) VALUES (?, ?, ?)`, id, title, r.ArtistName); err != nil {
			return Entry{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Entry{}, false, err
	}
	if added > 0 {
		if _, err := c.Enqueue(ctx, id); err != nil {
			return Entry{}, false, err
		}
	}
	found, err := c.Search(ctx, Query{id: id})
	if err == nil && len(found) == 0 {
		err = ErrNotFound // deleted meanwhile
	}
	if err != nil {
		return Entry{}, false, err
	}
	return found[0], added > 0, nil
}

// userPackDescription describes every pack the user made.
const userPackDescription = "A pack you made."

// ErrExists means another pack the user made has the title, letter case aside.
var ErrExists = errors.New("catalog: a pack you made has this title")

// PackTitle returns a pack title trimmed, and whether it can be one: 1 to 60 characters.
func PackTitle(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	return s, n > 0 && n <= 60
}

// CreatePack makes an empty pack of the user's with the given title, which the caller checked
// with PackTitle. A title another of the user's packs has is ErrExists.
func (c *Catalog) CreatePack(ctx context.Context, title string) (Pack, error) {
	var b [8]byte
	_, _ = rand.Read(b[:]) // never fails: it crashes the program instead
	p := Pack{ID: "pack-" + hex.EncodeToString(b[:]), Title: title, Description: userPackDescription, User: true}
	res, err := c.DB.ExecContext(ctx, `INSERT INTO user_packs (id, title) VALUES (?, ?) ON CONFLICT DO NOTHING`, p.ID, p.Title)
	if err != nil {
		return Pack{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return Pack{}, cmp.Or(err, ErrExists)
	}
	return p, nil
}

// dropPack takes pack ?1 out of the packs of the entries that have it.
const dropPack = `UPDATE catalog SET entry = json_set(entry, '$.packs', json((SELECT json_group_array(value) FROM json_each(entry, '$.packs') WHERE value != ?1)))
	WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?1)`

// RenamePack gives a pack the user made the title, which the caller checked with PackTitle. A
// title another of the user's packs has is ErrExists.
func (c *Catalog) RenamePack(ctx context.Context, pack, title string) (Pack, error) {
	if err := c.userPack(ctx, pack); err != nil {
		return Pack{}, err
	}
	res, err := c.DB.ExecContext(ctx, `UPDATE OR IGNORE user_packs SET title = ? WHERE id = ?`, title, pack)
	if err != nil {
		return Pack{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return Pack{}, cmp.Or(err, ErrExists)
	}
	packs, err := c.Packs()
	if i := slices.IndexFunc(packs, func(p Pack) bool { return p.ID == pack }); err == nil && i >= 0 {
		return packs[i], nil
	}
	return Pack{}, cmp.Or(err, ErrNotFound) // deleted meanwhile
}

// DeletePack deletes a pack the user made. Its songs stay in their other packs and in the
// library; those in neither leave the catalog (prune).
func (c *Catalog) DeletePack(ctx context.Context, pack string) error {
	ids, err := c.packIDs(ctx, pack)
	if err != nil {
		return err
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM user_packs WHERE id = ?`, pack)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrNotFound)
	}
	if _, err := tx.ExecContext(ctx, dropPack, pack); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return c.prune(ctx, ids)
}

// packIDs returns the ids of a pack's entries, oldest first.
func (c *Catalog) packIDs(ctx context.Context, pack string) ([]string, error) {
	ids := []string{}
	err := c.each(ctx, `SELECT id FROM catalog WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?) ORDER BY rowid`,
		func(r []string) { ids = append(ids, r[0]) }, pack)
	return ids, err
}

// prune drops the entries among ids that are in no pack and not in the library, as Load does at
// the next start, and cancels their fetches. Library songs are never touched.
func (c *Catalog) prune(ctx context.Context, ids []string) error {
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	var gone []string
	if err := c.each(ctx, `SELECT c.id FROM catalog c WHERE c.id IN (SELECT value FROM json_each(?))
		AND json_array_length(c.entry, '$.packs') = 0 AND NOT EXISTS (SELECT 1 FROM songs s WHERE s.id = c.song_id)`,
		func(r []string) { gone = append(gone, r[0]) }, string(list)); err != nil || len(gone) == 0 {
		return err
	}
	jobs, err := index.CancelJobs(ctx, c.DB, gone)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		c.Cancel(j.ID) // a no-op unless Run is fetching it
	}
	if list, err = json.Marshal(gone); err != nil {
		return err
	}
	_, err = c.DB.ExecContext(ctx, `DELETE FROM catalog WHERE id IN (SELECT value FROM json_each(?1));
		DELETE FROM catalog_fts WHERE id IN (SELECT value FROM json_each(?1))`, string(list))
	return err
}

// AddToPack puts a catalog entry in a pack the user made; it may be there already.
func (c *Catalog) AddToPack(ctx context.Context, pack, id string) error {
	if err := c.userPackEntry(ctx, pack, id); err != nil {
		return err
	}
	_, err := c.DB.ExecContext(ctx, `UPDATE catalog SET entry = json_insert(entry, '$.packs[#]', ?1)
		WHERE id = ?2 AND NOT EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?1)`, pack, id)
	return err
}

// RemoveFromPack takes a catalog entry out of one of the user's packs (mine, or one they made);
// it may not be in it. An entry left in no pack and not in the library leaves the catalog (prune).
func (c *Catalog) RemoveFromPack(ctx context.Context, pack, id string) error {
	err := c.hasEntry(ctx, id)
	if pack != minePack {
		err = c.userPackEntry(ctx, pack, id)
	}
	if err != nil {
		return err
	}
	if _, err := c.DB.ExecContext(ctx, dropPack+` AND id = ?2`, pack, id); err != nil {
		return err
	}
	return c.prune(ctx, []string{id})
}

// userPackEntry is ErrNotFound unless pack is one the user made and the catalog has entry id.
func (c *Catalog) userPackEntry(ctx context.Context, pack, id string) error {
	if err := c.userPack(ctx, pack); err != nil {
		return err
	}
	return c.hasEntry(ctx, id)
}

// hasEntry is ErrNotFound unless the catalog has entry id.
func (c *Catalog) hasEntry(ctx context.Context, id string) error {
	var ok bool
	if err := c.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM catalog WHERE id = ?)`, id).Scan(&ok); err != nil || !ok {
		return cmp.Or(err, ErrNotFound)
	}
	return nil
}

// userPack is ErrNotFound unless pack is one the user made.
func (c *Catalog) userPack(ctx context.Context, pack string) error {
	var ok bool
	if err := c.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_packs WHERE id = ?)`, pack).Scan(&ok); err != nil || !ok {
		return cmp.Or(err, ErrNotFound)
	}
	return nil
}

// PackFile is a pack as a file the user exports and imports: the shape of the curated
// packs/*.json files, so one of those imports as it is.
type PackFile struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Songs       []packSong `json:"songs"`
}

// maxPackSongs is the most songs an imported pack may have.
const maxPackSongs = 1000

// BadPack is why a file cannot be imported as a pack, in a sentence for the user.
type BadPack string

func (b BadPack) Error() string { return string(b) }

// ImportPack makes a pack of the user's from a pack file (PackFile), all or nothing: a file with
// anything wrong is a BadPack, a title another of the user's packs has ErrExists. Each song joins
// the catalog entry of its artist and title, or becomes a new entry with the file's facts; like
// a curated song it is looked up online only when fetched. The file's id and description are not
// kept.
func (c *Catalog) ImportPack(ctx context.Context, file []byte) (Pack, error) {
	var doc PackFile
	dec := json.NewDecoder(bytes.NewReader(file))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return Pack{}, BadPack("This file is not a pack: " + err.Error() + ".")
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return Pack{}, BadPack("This file holds more than one pack.")
	}
	title, ok := PackTitle(doc.Title)
	switch {
	case !ok:
		return Pack{}, BadPack("The pack's title must be 1 to 60 characters.")
	case len(doc.Songs) == 0:
		return Pack{}, BadPack("The pack has no songs.")
	case len(doc.Songs) > maxPackSongs:
		return Pack{}, BadPack(fmt.Sprintf("The pack has %d songs; at most %d can be imported.", len(doc.Songs), maxPackSongs))
	}
	ids, seen, year := make([]string, len(doc.Songs)), map[string]bool{}, time.Now().Year()
	for i := range doc.Songs {
		s := &doc.Songs[i]
		s.Title, s.Artist = strings.TrimSpace(s.Title), strings.TrimSpace(s.Artist)
		ids[i] = slug(s.Artist, s.Title)
		problem := s.problem(year)
		if problem == "" && seen[ids[i]] {
			problem = "it is in the pack twice"
		}
		if problem != "" {
			return Pack{}, BadPack(fmt.Sprintf("Song %d (%q by %q): %s.", i+1, s.Title, s.Artist, problem))
		}
		seen[ids[i]] = true
	}

	var b [8]byte
	_, _ = rand.Read(b[:]) // never fails: it crashes the program instead
	p := Pack{ID: "pack-" + hex.EncodeToString(b[:]), Title: title, Description: userPackDescription, Count: len(ids), User: true}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return Pack{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO user_packs (id, title) VALUES (?, ?) ON CONFLICT DO NOTHING`, p.ID, p.Title)
	if err != nil {
		return Pack{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return Pack{}, cmp.Or(err, ErrExists)
	}
	for i, s := range doc.Songs {
		entry, err := json.Marshal(details{
			Year: s.Year, Decade: decade(s.Year), Genres: orEmpty(s.Genres),
			Language: s.Language, Duet: s.Duet, Packs: []string{p.ID},
		})
		if err != nil {
			return Pack{}, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry) VALUES (?, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
			ids[i], s.Title, s.Artist, string(entry))
		if err != nil {
			return Pack{}, err
		}
		added, err := res.RowsAffected()
		if err != nil {
			return Pack{}, err
		}
		stmt, args := `INSERT INTO catalog_fts (id, title, artist) VALUES (?, ?, ?)`, []any{ids[i], s.Title, s.Artist}
		if added == 0 { // the catalog has the song: it keeps its facts
			stmt, args = `UPDATE catalog SET entry = json_insert(entry, '$.packs[#]', ?) WHERE id = ?`, []any{p.ID, ids[i]}
		}
		if _, err := tx.ExecContext(ctx, stmt, args...); err != nil {
			return Pack{}, err
		}
	}
	return p, tx.Commit()
}

// problem says what is wrong with a song of an imported pack, or "" when nothing is. As for
// curated packs, except that year, genres and language may be left out: songs added from LRCLIB
// have none, and their packs export without them.
func (s packSong) problem(maxYear int) string {
	switch {
	case s.Title == "" || s.Artist == "":
		return "it needs a title and an artist"
	case utf8.RuneCountInString(s.Title) > 200 || utf8.RuneCountInString(s.Artist) > 200:
		return "its title and artist must be at most 200 characters each"
	case slug(s.Artist, s.Title) == "":
		return "its title and artist need a letter or a digit"
	case s.Year != 0 && (s.Year < 1900 || s.Year > maxYear):
		return fmt.Sprintf("its year must be from 1900 to %d", maxYear)
	case s.Language != "" && !language.MatchString(s.Language):
		return `its language must be a two-letter code in lower case, like "en"`
	case len(s.Genres) > 10 || slices.ContainsFunc(s.Genres, func(g string) bool {
		return strings.TrimSpace(g) == "" || utf8.RuneCountInString(g) > 40
	}):
		return "it may have up to 10 genres, each a name of at most 40 characters"
	}
	return ""
}

// ExportPack returns one of the user's packs (mine, or one they made) as a pack file that
// ImportPack reads back, its songs by artist and title. Its id is its title's slug, so the file
// can become a curated pack too.
func (c *Catalog) ExportPack(ctx context.Context, pack string) (PackFile, error) {
	packs, err := c.Packs()
	i := slices.IndexFunc(packs, func(p Pack) bool { return p.ID == pack && (p.User || p.ID == minePack) })
	if err != nil || i < 0 {
		return PackFile{}, cmp.Or(err, ErrNotFound)
	}
	doc := PackFile{ID: cmp.Or(slug("", packs[i].Title), "pack"), Title: packs[i].Title, Description: packs[i].Description, Songs: []packSong{}}
	err = c.each(ctx, `SELECT title, artist, entry FROM catalog WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?)
		ORDER BY artist COLLATE NOCASE, title COLLATE NOCASE`, func(r []string) {
		var d details
		_ = json.Unmarshal([]byte(r[2]), &d) // Search reads every entry the same way
		doc.Songs = append(doc.Songs, packSong{Title: r[0], Artist: r[1], Year: d.Year, Genres: orEmpty(d.Genres), Language: d.Language, Duet: d.Duet})
	}, pack)
	return doc, err
}

// orEmpty is genres, or an empty list for nil: the API and pack files list no genres as [].
func orEmpty(genres []string) []string {
	if genres == nil {
		return []string{}
	}
	return genres
}
