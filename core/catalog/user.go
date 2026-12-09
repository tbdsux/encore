package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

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
