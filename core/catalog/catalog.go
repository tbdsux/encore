package catalog

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// Catalog is the song catalog: curated packs of songs, fetched into the library on demand.
type Catalog struct {
	DB      *sql.DB
	Online  *sources.YtDlp // fetching is off while it has no yt-dlp
	Lyrics  *lyrics.LRCLIB // nil: fetching is off
	Library func() string  // the music folder; nil or "" turns fetching off
	AI      *ai.Runner     // nil: fetched songs are not upgraded
	wake    chan struct{}
	online  online  // Online, or a fake in tests
	lrclib  records // Lyrics, or a fake in tests; nil: fetching is off

	mu      sync.Mutex
	running string             // the id of the job fetch is running, "" when none
	stop    context.CancelFunc // cancels that fetch
}

// New returns the catalog over the index db; Load fills it and Run fetches what gets queued.
func New(db *sql.DB, online *sources.YtDlp, lrclib *lyrics.LRCLIB, library func() string, runner *ai.Runner) *Catalog {
	c := &Catalog{DB: db, Online: online, Lyrics: lrclib, Library: library, AI: runner, wake: make(chan struct{}, 1), online: online}
	if lrclib != nil { // a nil *LRCLIB in the interface would not be nil
		c.lrclib = lrclib
	}
	return c
}

// Entry statuses (openapi.yaml#/components/schemas/CatalogStatus).
const (
	StatusNew         = "new"
	StatusQueued      = "queued"
	StatusFetching    = "fetching"
	StatusUnavailable = "unavailable"
	StatusFailed      = "failed"
	StatusInLibrary   = "in_library"
	StatusUpgrading   = "upgrading"
	StatusReady       = "ready"
	StatusNeedsReview = "needs_review"
)

// Statuses lists every entry status.
var Statuses = []string{
	StatusNew, StatusQueued, StatusFetching, StatusUnavailable, StatusFailed,
	StatusInLibrary, StatusUpgrading, StatusReady, StatusNeedsReview,
}

var (
	// ErrNotFound means no catalog entry or pack has the id.
	ErrNotFound = errors.New("catalog: not found")
	// ErrNoOnline means fetching is off: the server has no yt-dlp (or no LRCLIB client).
	ErrNoOnline = errors.New("catalog: fetching needs yt-dlp")
	// ErrNoLibrary means fetching is off: no music folder is chosen.
	ErrNoLibrary = errors.New("catalog: fetching needs a music folder")
	// ErrNoAnswer means LRCLIB could not be reached, or refused (as when rate limiting); for
	// Candidates, the online search too.
	ErrNoAnswer = errors.New("catalog: LRCLIB did not answer")
)

// Pack is a curated pack of catalog songs (openapi.yaml#/components/schemas/CatalogPack).
type Pack struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Count       int    `json:"count"`
	User        bool   `json:"user,omitempty"` // made by the user (CreatePack): songs can be added and removed
}

// details are an entry's facts, as the catalog table's entry column holds them.
type details struct {
	Year     int      `json:"year,omitempty"`
	Decade   string   `json:"decade,omitempty"`
	Genres   []string `json:"genres"`
	Language string   `json:"language,omitempty"`
	Duet     bool     `json:"duet"`
	Packs    []string `json:"packs"`
}

// stored is what the catalog table's entry column holds: an entry's details, for a user entry the
// LRCLIB record the user picked, and the upload the user picked for its next fetch (EnqueueUpload).
type stored struct {
	details
	LrclibID string `json:"lrclibId,omitempty"`
	VideoID  string `json:"videoId,omitempty"`
}

// minePack is the pack of the songs the user added (AddUser).
const minePack = "mine"

// Entry is a catalog song and where it stands (openapi.yaml#/components/schemas/CatalogEntry).
type Entry struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	details
	User   bool   `json:"user,omitempty"` // added by the user (AddUser)
	Status string `json:"status"`
	SongID string `json:"songId,omitempty"`
	Error  string `json:"error,omitempty"`
	// Capabilities, Alignment and DurationMs are the linked song's.
	Capabilities *library.Capabilities `json:"capabilities,omitempty"`
	Alignment    *library.Alignment    `json:"alignment,omitempty"`
	DurationMs   int64                 `json:"durationMs,omitempty"`
	Job          *EntryJob             `json:"job,omitempty"`
}

// EntryJob is an entry's queued or running job: its fetch, else its song's upgrade.
type EntryJob struct {
	Status string `json:"status"`
	// Ahead counts the jobs of its type that run before it, in NextJob's order, the running one
	// included.
	Ahead     int    `json:"ahead"`
	StartedAt string `json:"startedAt,omitempty"` // a running job's, RFC 3339
}

// packFiles are the curated packs, listed in file name order.
//
//go:embed packs/*.json
var packFiles embed.FS

// packFile is one packs/*.json file.
type packFile struct {
	Pack
	Songs []packSong `json:"songs"`
}

// packSong is a song of a pack file. Year and language are left out of files written when
// unknown, as for songs added from LRCLIB.
type packSong struct {
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Year     int      `json:"year,omitempty"`
	Genres   []string `json:"genres"`
	Language string   `json:"language,omitempty"`
	Duet     bool     `json:"duet"`
}

// readPacks parses the embedded packs, once.
var readPacks = sync.OnceValues(func() ([]packFile, error) {
	names, err := fs.Glob(packFiles, "packs/*.json")
	if err != nil {
		return nil, err
	}
	packs := make([]packFile, len(names))
	for i, name := range names {
		b, err := packFiles.ReadFile(name)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&packs[i]); err != nil {
			return nil, fmt.Errorf("catalog: %s: %w", name, err)
		}
		packs[i].Count = len(packs[i].Songs)
	}
	return packs, nil
})

// Packs returns the curated packs, then the user's own (pack mine) once they added a song, then
// the packs the user made, oldest first.
//
//nolint:contextcheck // quick counts; a context parameter would change every caller
func (c *Catalog) Packs() ([]Pack, error) {
	ctx := context.Background()
	files, err := readPacks()
	packs := make([]Pack, len(files))
	for i, f := range files {
		packs[i] = f.Pack
	}
	mine := Pack{ID: minePack, Title: "My songs", Description: "Songs you added from LRCLIB."}
	if err == nil {
		err = c.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM catalog
			WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?)`, minePack).Scan(&mine.Count)
	}
	if mine.Count > 0 {
		packs = append(packs, mine)
	}
	if err == nil {
		err = c.each(ctx, `SELECT p.id, p.title, (SELECT COUNT(*) FROM catalog
			WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = p.id)) FROM user_packs p ORDER BY p.rowid`, func(r []string) {
			n, _ := strconv.Atoi(r[2])
			packs = append(packs, Pack{ID: r[0], Title: r[1], Description: userPackDescription, Count: n, User: true})
		})
	}
	return packs, err
}

// inUserPack is true of a pack id (json_each's value) that is the user's: pack mine or one they
// made. Load keeps those packs of an entry; the curated ones it sets from the pack files.
const inUserPack = `(value = 'mine' OR value IN (SELECT id FROM user_packs))`

// Load writes the embedded packs into the catalog table, keeping song links and errors.
func (c *Catalog) Load(ctx context.Context) error {
	packs, err := readPacks()
	if err != nil {
		return err
	}
	type row struct {
		title, artist string
		details
	}
	rows := map[string]*row{}
	for _, p := range packs {
		for _, s := range p.Songs {
			id := slug(s.Artist, s.Title)
			if rows[id] == nil {
				rows[id] = &row{s.Title, s.Artist, details{Year: s.Year, Decade: decade(s.Year), Genres: s.Genres, Language: s.Language, Duet: s.Duet}}
			}
			rows[id].Packs = append(rows[id].Packs, p.ID)
		}
	}
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	ids := make([]string, 0, len(rows))
	for id, r := range rows {
		ids = append(ids, id)
		entry, err := json.Marshal(r.details)
		if err != nil {
			return err
		}
		curated, err := json.Marshal(r.Packs)
		if err != nil {
			return err
		}
		// A song keeps the user's packs (mine, and those they made), a song the user added the
		// record they picked, and an upload picked for the next fetch stays picked (json_patch
		// drops a null lrclibId or videoId).
		if _, err := tx.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry) VALUES (?1, ?2, ?3, ?4)
			ON CONFLICT (id) DO UPDATE SET title = excluded.title, artist = excluded.artist, entry = json_patch(
				json_set(excluded.entry, '$.packs', json((SELECT json_group_array(value) FROM (SELECT value FROM json_each(?5)
					UNION ALL SELECT value FROM json_each(catalog.entry, '$.packs') WHERE `+inUserPack+`)))),
				json_object('videoId', json_extract(catalog.entry, '$.videoId'),
					'lrclibId', CASE WHEN catalog.user THEN json_extract(catalog.entry, '$.lrclibId') END))`,
			id, r.title, r.artist, string(entry), string(curated)); err != nil {
			return err
		}
	}
	current, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	// Links to songs gone from the library go, as do those link no longer makes (to the user's
	// own files or saved karaoke videos, before it took online saves without video only): Get
	// fetches those songs.
	if _, err := tx.ExecContext(ctx, `UPDATE catalog SET song_id = '' WHERE song_id != '' AND song_id NOT IN (SELECT id FROM songs
		WHERE json_extract(manifest, '$.source.type') = 'external_adapter' AND json_extract(manifest, '$.assets.video') IS NULL)`); err != nil {
		return err
	}
	// Songs dropped from every curated pack go, unless they are in the library or in one of the
	// user's packs (mine, or one they made): those stay, in the user's packs only.
	for _, stmt := range []string{
		`DELETE FROM catalog WHERE song_id = '' AND id NOT IN (SELECT value FROM json_each(?))
			AND NOT EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE ` + inUserPack + `)`,
		`UPDATE catalog SET entry = json_set(entry, '$.packs', json((SELECT json_group_array(value) FROM json_each(entry, '$.packs') WHERE ` + inUserPack + `)))
			WHERE id NOT IN (SELECT value FROM json_each(?))`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, string(current)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_fts;
		INSERT INTO catalog_fts (id, title, artist) SELECT id, title, artist FROM catalog`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return c.link(ctx)
}

// link points entries without a library song at an online save of the same title and artist (a
// folder bundle without video, which the AI worker can upgrade), so songs the user saved already
// count as fetched. The user's own files, karaoke or live versions among them, are not the
// recording the catalog means.
func (c *Catalog) link(ctx context.Context) error {
	type song struct{ id, title, path string }
	have := map[string][]song{}
	if err := c.each(ctx, `SELECT id, title, artist, path FROM songs
		WHERE json_extract(manifest, '$.source.type') = 'external_adapter' AND json_extract(manifest, '$.assets.video') IS NULL`, func(r []string) {
		key := songKey(r[1], r[2])
		have[key] = append(have[key], song{r[0], r[1], r[3]})
	}); err != nil {
		return err
	}
	links := map[string]string{}
	if err := c.each(ctx, `SELECT id, title, artist FROM catalog WHERE song_id NOT IN (SELECT id FROM songs)`, func(r []string) {
		for _, s := range have[songKey(r[1], r[2])] {
			// Either title may mark another recording: a live pick is not the studio save.
			if !altered(s.title, r[1]) && !altered(r[1], s.title) && ai.Upgradable(s.path) {
				links[r[0]] = s.id
				break
			}
		}
	}); err != nil {
		return err
	}
	for id, songID := range links {
		if _, err := c.DB.ExecContext(ctx, `UPDATE catalog SET song_id = ?, unavailable = 0, error = '' WHERE id = ?`, songID, id); err != nil {
			return err
		}
	}
	return nil
}

// each runs a query of text columns and calls fn with each row.
func (c *Catalog) each(ctx context.Context, query string, fn func(row []string), args ...any) error {
	rows, err := c.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	row, dest := make([]string, len(cols)), make([]any, len(cols))
	for i := range row {
		dest[i] = &row[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		fn(row)
	}
	return rows.Err()
}

// songKey is what a library song and a catalog entry must share to be the same song.
func songKey(title, artist string) string {
	clean := func(s string) string { return strings.ToLower(cmp.Or(lyrics.CleanTitle(s), s)) }
	return clean(title) + "\x00" + clean(artist)
}

// Query narrows Search. Zero fields match every entry; Limit 0 means 200.
type Query struct {
	// Q matches entries whose title or artist has every word of it as a word prefix.
	Q                   string
	Pack, Genre, Decade string
	Duet                bool
	Status              string
	Limit               int
	id                  string // one entry
}

// Search returns the entries that match q with their status: best match first, or by artist and
// title when q.Q is empty.
func (c *Catalog) Search(ctx context.Context, q Query) ([]Entry, error) {
	from, order := `catalog c`, `c.artist COLLATE NOCASE, c.title COLLATE NOCASE`
	conds, args := []string{"1"}, []any{}
	if match := ftsQuery(q.Q); match != "" {
		from, order = `catalog_fts JOIN catalog c ON c.id = catalog_fts.id`, `bm25(catalog_fts, 0, 10, 8)`
		conds, args = append(conds, `catalog_fts MATCH ?`), append(args, match)
	}
	if q.id != "" {
		conds, args = append(conds, `c.id = ?`), append(args, q.id)
	}
	if q.Pack != "" {
		conds, args = append(conds, `EXISTS (SELECT 1 FROM json_each(c.entry, '$.packs') WHERE value = ?)`), append(args, q.Pack)
	}
	if q.Genre != "" {
		conds, args = append(conds, `EXISTS (SELECT 1 FROM json_each(c.entry, '$.genres') WHERE value = ? COLLATE NOCASE)`), append(args, q.Genre)
	}
	if q.Decade != "" {
		conds, args = append(conds, `json_extract(c.entry, '$.decade') = ?`), append(args, q.Decade)
	}
	if q.Duet {
		conds = append(conds, `json_extract(c.entry, '$.duet')`)
	}
	limit := cmp.Or(q.Limit, 200)
	if q.Status != "" {
		args = append(args, -1) // the status is known only once derived
	} else {
		args = append(args, limit)
	}
	//nolint:gosec // fixed SQL, values are arguments
	rows, err := c.DB.QueryContext(ctx, `SELECT c.id, c.title, c.artist, c.entry, c.user, c.error, c.unavailable, COALESCE(s.id, ''), COALESCE(s.manifest, '')
		FROM `+from+` LEFT JOIN songs s ON s.id = c.song_id
		WHERE `+strings.Join(conds, " AND ")+` ORDER BY `+order+` LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	type found struct {
		Entry
		manifest    []byte
		unavailable bool
		err         string
	}
	var all []found
	for rows.Next() {
		var f found
		var entry []byte
		if err := rows.Scan(&f.ID, &f.Title, &f.Artist, &entry, &f.User, &f.err, &f.unavailable, &f.SongID, &f.manifest); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := json.Unmarshal(entry, &f.details); err != nil {
			_ = rows.Close()
			return nil, err
		}
		all = append(all, f)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	jobs, err := c.activeJobs(ctx)
	if err != nil {
		return nil, err
	}
	entries := []Entry{}
	for _, f := range all {
		if err := c.derive(ctx, &f.Entry, f.manifest, f.unavailable, f.err, jobs); err != nil {
			return nil, err
		}
		if q.Status == "" || f.Status == q.Status {
			entries = append(entries, f.Entry)
		}
		if len(entries) == limit {
			break
		}
	}
	return entries, nil
}

// activeJob is a queued or running job as derive reports it.
type activeJob struct {
	EntryJob
	err string // why it waits
}

// activeJobs returns the queued and running jobs, keyed by jobKey, with how many jobs of their
// type run first. Without a runner no upgrade runs, so none is returned: upgrades queued while the
// server had one wait for the next run that does.
func (c *Catalog) activeJobs(ctx context.Context) (map[string]activeJob, error) {
	offline := c.Library != nil && c.Library() != "" && !library.Reachable(ctx, c.DB, c.Library())
	rows, err := c.DB.QueryContext(ctx, `SELECT type, status, song_id, catalog_id, error, started_at FROM jobs
		WHERE status IN ('queued', 'running') ORDER BY type, status = 'queued', priority DESC, created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	jobs, ahead := map[string]activeJob{}, map[string]int{}
	for rows.Next() {
		var typ, songID, catalogID string
		var startedAt int64
		var a activeJob
		if err := rows.Scan(&typ, &a.Status, &songID, &catalogID, &a.err, &startedAt); err != nil {
			return nil, err
		}
		a.Ahead = ahead[typ]
		ahead[typ]++
		if a.Status == index.JobRunning && startedAt > 0 {
			a.StartedAt = time.Unix(0, startedAt).UTC().Format(time.RFC3339)
		}
		key := jobKey(index.JobDownload, catalogID)
		switch {
		case typ == index.JobUpgrade && c.AI == nil:
			continue
		case typ == index.JobUpgrade:
			key = jobKey(typ, songID)
		case offline && a.Status == index.JobQueued:
			a.err = folderOffline
		}
		if _, ok := jobs[key]; !ok {
			jobs[key] = a
		}
	}
	return jobs, rows.Err()
}

// jobKey keys activeJobs: a download by its catalog entry, an upgrade by its song.
func jobKey(typ, id string) string { return typ + "\x00" + id }

// derive sets an entry's status, error and job from its song's manifest ("" when it has none) and
// the jobs for it.
func (c *Catalog) derive(ctx context.Context, e *Entry, manifest []byte, unavailable bool, errMsg string, jobs map[string]activeJob) error {
	if e.Packs == nil {
		e.Packs = []string{}
	}
	var m library.Manifest
	if e.SongID != "" {
		if err := json.Unmarshal(manifest, &m); err != nil {
			return err
		}
		e.Capabilities, e.Alignment, e.DurationMs = &m.Capabilities, m.Alignment, m.DurationMs
	}
	// A first fetch, or one of an upload the user picked to replace the entry's song (EnqueueUpload).
	if active, ok := jobs[jobKey(index.JobDownload, e.ID)]; ok {
		e.Status, e.Error, e.Job = StatusQueued, active.err, &active.EntryJob
		if active.Status == index.JobRunning {
			e.Status = StatusFetching
		}
		return nil
	}
	if e.SongID == "" {
		if unavailable {
			e.Status, e.Error = StatusUnavailable, errMsg
			return nil
		}
		last, ok, err := index.LatestJob(ctx, c.DB, index.JobDownload, "", e.ID)
		e.Status = StatusNew
		// A failed replace names the song it would have replaced: once that song is removed, the
		// entry did not fail, it is new.
		if ok && last.Status == index.JobFailed && last.SongID == "" {
			e.Status, e.Error = StatusFailed, last.Error
		}
		return err
	}
	if active, ok := jobs[jobKey(index.JobUpgrade, e.SongID)]; ok {
		e.Status, e.Error, e.Job = StatusUpgrading, cmp.Or(active.err, errMsg), &active.EntryJob
		return nil
	}
	if !m.Capabilities.HasThreeStems && !m.Capabilities.HasTwoStems {
		last, ok, err := index.LatestJob(ctx, c.DB, index.JobUpgrade, e.SongID, "")
		if err != nil {
			return err
		}
		e.Status = StatusInLibrary
		if ok && last.Status == index.JobFailed {
			e.Error = last.Error
		}
	} else {
		e.Status = StatusReady
		failed := slices.IndexFunc(m.Warnings, func(w string) bool { return strings.HasPrefix(w, "Word sync failed") })
		switch {
		case m.Reviewed: // the user checked it: Looks good
		case failed >= 0:
			e.Status, e.Error = StatusNeedsReview, m.Warnings[failed]
		case !wordSynced(m):
			e.Status, e.Error = StatusNeedsReview, syncReport(m.Alignment)
		}
	}
	// Why the upload the user last picked could not replace the song (fetch): the newest news.
	e.Error = cmp.Or(errMsg, e.Error)
	return nil
}

// syncReport says how word sync went for a song that needs review: "53 of 68 lines word-synced;
// lyrics moved −1.4 s".
func syncReport(a *library.Alignment) string {
	if a == nil || a.Lines == 0 {
		return "The lyrics are not word-synced."
	}
	report := fmt.Sprintf("%d of %d lines word-synced", a.Aligned, a.Lines)
	if tenths := math.Round(float64(a.ShiftMs) / 100); tenths != 0 {
		report += "; lyrics moved " + strings.Replace(fmt.Sprintf("%+.1f s", tenths/10), "-", "−", 1)
	}
	return report
}

// wordSynced reports whether a song with stems has the lyric timing a ready song needs: none
// without lyrics, else word sync that kept at least 80% of the lines it tried to align.
func wordSynced(m library.Manifest) bool {
	_, lyrics := m.Assets["lyrics"]
	a := m.Alignment
	return !lyrics || m.Capabilities.HasWordSync && (a == nil || a.Lines == 0 || 5*a.Aligned >= 4*a.Lines)
}

// Enqueue queues an entry's download ahead of every pack's, the latest first, and returns its
// job. An entry already in the library answers with its song's queued or running AI upgrade, or
// with a done job naming the song.
func (c *Catalog) Enqueue(ctx context.Context, id string) (index.Job, error) {
	if err := c.link(ctx); err != nil { // a song scanned since: link it, not a second copy
		return index.Job{}, err
	}
	songID, err := c.songOf(ctx, id)
	if err != nil {
		return index.Job{}, err
	}
	if songID != "" {
		if c.AI != nil {
			if j, ok, err := index.ActiveJob(ctx, c.DB, index.JobUpgrade, songID, ""); err != nil || ok {
				return j, err
			}
		}
		if j, ok, err := index.LatestJob(ctx, c.DB, index.JobDownload, songID, id); err != nil || ok && j.Status == index.JobDone {
			return j, err
		}
		return index.Job{ID: "dl-" + id, Type: index.JobDownload, Status: index.JobDone, SongID: songID, CatalogID: id}, nil
	}
	if _, err := c.folder(); err != nil {
		return index.Job{}, err
	}
	return c.queue(ctx, id, int(time.Now().Unix())) // the song the host waits for, as upgrade-now's
}

// EnqueueUpload queues the fetch of one upload (a YouTube video id) for an entry, the user's pick
// among Candidates or from a pasted link, at the front, and returns its job. Its song, once saved,
// replaces the entry's, which goes to the trash (RemoveSong).
func (c *Catalog) EnqueueUpload(ctx context.Context, id, videoID string) (index.Job, error) {
	if _, err := c.folder(); err != nil {
		return index.Job{}, err
	}
	res, err := c.DB.ExecContext(ctx, `UPDATE catalog SET entry = json_set(entry, '$.videoId', ?) WHERE id = ?`, videoID, id)
	if err != nil {
		return index.Job{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return index.Job{}, cmp.Or(err, ErrNotFound)
	}
	return c.queue(ctx, id, int(time.Now().Unix()))
}

// Candidates returns the uploads a fetch ranks for an entry's song (pickUpload), best first,
// without the one its library song came from.
func (c *Catalog) Candidates(ctx context.Context, id string) ([]sources.Candidate, error) {
	if !c.online.Available() || c.lrclib == nil {
		return nil, ErrNoOnline
	}
	var title, artist, source string
	var entry []byte
	err := c.DB.QueryRowContext(ctx, `SELECT c.title, c.artist, c.entry, COALESCE(json_extract(s.manifest, '$.source.reference'), '')
		FROM catalog c LEFT JOIN songs s ON s.id = c.song_id WHERE c.id = ?`, id).Scan(&title, &artist, &entry, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var d stored
	if err := json.Unmarshal(entry, &d); err != nil {
		return nil, err
	}
	clusters, err := c.clusters(ctx, title, artist, d.LrclibID)
	var ranked []sources.Candidate
	if err == nil {
		_, ranked, err = pickUpload(clusters, title, artist, func(q string) ([]sources.Candidate, error) {
			return c.online.Search(ctx, q, 10)
		})
	}
	switch {
	case errors.Is(err, lyrics.ErrNoSyncedLyrics), errors.Is(err, noUpload):
		return []sources.Candidate{}, nil
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	current, _ := sources.IDFromURL(source)
	return slices.DeleteFunc(ranked, func(u sources.Candidate) bool { return u.ID == current }), nil
}

// RemoveSong moves a song's folder bundle to the trash (library.Trash), its queued or running AI
// upgrade cancelled first, and unlinks it from the catalog. runner may be nil.
func RemoveSong(ctx context.Context, db *sql.DB, runner *ai.Runner, songID string) error {
	j, ok, err := index.ActiveJob(ctx, db, index.JobUpgrade, songID, "")
	if err != nil {
		return err
	}
	if ok {
		if _, err := index.CancelJob(ctx, db, j.ID); err != nil && !errors.Is(err, index.ErrFinished) {
			return err
		}
		runner.Cancel(j.ID) // before the move: the worker writes into the bundle
	}
	if err := library.Trash(ctx, db, songID); err != nil {
		return err
	}
	// What a failed replace of it recorded goes with it: the entry offers Get.
	_, err = db.ExecContext(ctx, `UPDATE catalog SET song_id = '', unavailable = 0, error = '' WHERE song_id = ?`, songID)
	return err
}

// CancelFetches cancels the downloads of the entries linked to a song, an upload picked to
// replace it among them, and drops those picks, so removing the song sticks.
func (c *Catalog) CancelFetches(ctx context.Context, songID string) error {
	var ids []string
	if err := c.each(ctx, `SELECT id FROM catalog WHERE song_id = ?`, func(r []string) { ids = append(ids, r[0]) }, songID); err != nil || len(ids) == 0 {
		return err // none: CancelJobs(nil) would cancel every job
	}
	jobs, err := index.CancelJobs(ctx, c.DB, ids)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Type == index.JobDownload {
			c.Cancel(j.ID)
		} else {
			c.AI.Cancel(j.ID) // nil-safe
		}
	}
	_, err = c.DB.ExecContext(ctx, `UPDATE catalog SET entry = json_remove(entry, '$.videoId') WHERE song_id = ?`, songID)
	return err
}

// Unpick drops the upload picked for an entry's next fetch (EnqueueUpload), once that fetch is
// cancelled: a later Get searches again.
func (c *Catalog) Unpick(ctx context.Context, id string) error {
	_, err := c.DB.ExecContext(ctx, `UPDATE catalog SET entry = json_remove(entry, '$.videoId') WHERE id = ?`, id)
	return err
}

// Cancel stops the fetch Run is running when its job has the given id, and reports whether it
// was. Mark the job cancelled first (index.CancelJob): the fetch then ends without recording.
func (c *Catalog) Cancel(jobID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == "" || c.running != jobID {
		return false
	}
	c.stop()
	return true
}

// EnqueuePack queues the download of every song of a pack (the user's own too: mine and those
// they made) that is not in the library and not queued yet, and returns those jobs.
func (c *Catalog) EnqueuePack(ctx context.Context, pack string) ([]index.Job, error) {
	packs, err := readPacks()
	if err != nil {
		return nil, err
	}
	var ids []string
	if i := slices.IndexFunc(packs, func(p packFile) bool { return p.ID == pack }); i >= 0 {
		for _, s := range packs[i].Songs {
			ids = append(ids, slug(s.Artist, s.Title))
		}
	} else if err := c.each(ctx, `SELECT id FROM catalog WHERE EXISTS (SELECT 1 FROM json_each(entry, '$.packs') WHERE value = ?) ORDER BY rowid`,
		func(r []string) { ids = append(ids, r[0]) }, pack); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if err := c.userPack(ctx, pack); err != nil {
			return nil, err
		}
		return []index.Job{}, nil // a pack the user made, still empty
	}
	if _, err := c.folder(); err != nil {
		return nil, err
	}
	if err := c.link(ctx); err != nil { // songs scanned since: link them, not second copies
		return nil, err
	}
	jobs := []index.Job{}
	for _, id := range ids {
		songID, err := c.songOf(ctx, id)
		if err != nil {
			return nil, err
		}
		_, active, err := index.ActiveJob(ctx, c.DB, index.JobDownload, "", id)
		if err != nil {
			return nil, err
		}
		if songID != "" || active {
			continue
		}
		j, err := c.queue(ctx, id, 0)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// songOf returns the library song an entry is linked to ("" when none, or when it left the
// library), or ErrNotFound.
func (c *Catalog) songOf(ctx context.Context, id string) (string, error) {
	var songID string
	err := c.DB.QueryRowContext(ctx, `SELECT COALESCE(s.id, '') FROM catalog c LEFT JOIN songs s ON s.id = c.song_id WHERE c.id = ?`, id).Scan(&songID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return songID, err
}

// queue queues an entry's download with a priority, forgetting what the last attempt found, and
// wakes Run.
func (c *Catalog) queue(ctx context.Context, id string, priority int) (index.Job, error) {
	if _, err := c.DB.ExecContext(ctx, `UPDATE catalog SET unavailable = 0, error = '' WHERE id = ?`, id); err != nil {
		return index.Job{}, err
	}
	j, err := index.AddJob(ctx, c.DB, index.Job{Type: index.JobDownload, CatalogID: id, Priority: priority})
	if err == nil {
		c.Wake()
	}
	return j, err
}

// Wake makes Run look for queued jobs now, e.g. after failed ones were queued again.
func (c *Catalog) Wake() {
	select {
	case c.wake <- struct{}{}:
	default: // already woken
	}
}

// folder returns the music folder to fetch into, or why fetching is off.
func (c *Catalog) folder() (string, error) {
	if !c.online.Available() || c.lrclib == nil {
		return "", ErrNoOnline
	}
	if c.Library == nil || c.Library() == "" {
		return "", ErrNoLibrary
	}
	return c.Library(), nil
}

const (
	// fetchGap spaces fetches out: LRCLIB asks clients to go easy on batch lookups.
	fetchGap = time.Second
	// retryAfter is how long a fetch that met network trouble waits before its one more try.
	retryAfter = 5 * time.Minute
	// folderOffline is why queued fetches wait while the music folder is not reachable.
	folderOffline = "Music folder not connected."
)

// fetchTimeout bounds one fetch: its lyrics, search and download. A variable for tests.
var fetchTimeout = 10 * time.Minute

// Run fetches queued catalog entries until ctx is done, one at a time. Queued entries wait while
// fetching is off, e.g. until a music folder is chosen, and while the folder is not reachable
// (library.Reachable), e.g. its drive is unplugged.
func (c *Catalog) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		if dir, err := c.folder(); err == nil && library.Reachable(ctx, c.DB, dir) {
			j, ok, err := index.NextJob(ctx, c.DB, index.JobDownload)
			if err != nil && ctx.Err() == nil {
				slog.Warn("catalog: next job", "err", err)
			}
			if ok {
				c.fetch(ctx, j, dir)
				select {
				case <-ctx.Done():
					return
				case <-time.After(fetchGap):
				}
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-tick.C:
			// Songs the library scanned since count as fetched.
			if err := c.link(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("catalog: linking library songs", "err", err)
			}
		}
	}
}

// fetch runs one download job into dir and records how it went on the job and the entry: done,
// failed, or back in the queue when it broke through no fault of the song's.
func (c *Catalog) fetch(ctx context.Context, j index.Job, dir string) {
	// Linked meanwhile, e.g. to the user's own copy scanned while a retried fetch waited: no
	// second copy.
	if err := c.link(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("catalog: linking library songs", "err", err)
	}
	old, err := c.songOf(ctx, j.CatalogID)
	video := c.picked(ctx, j.CatalogID)
	if err == nil && old != "" && video == "" {
		if err := index.FinishJob(ctx, c.DB, j.ID, index.JobDone, "", old); err != nil {
			slog.Warn("catalog: recording a fetch", "job", j.ID, "err", err)
		}
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	c.mu.Lock()
	c.running, c.stop = j.ID, cancel
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.running, c.stop = "", nil
		c.mu.Unlock()
	}()
	songID, err := c.resolve(fetchCtx, j.CatalogID, dir, video)
	if ctx.Err() != nil { // stopped mid-fetch, e.g. Encore quits: not a try, and not a crash
		if err := index.Release(context.WithoutCancel(ctx), c.DB, j.ID, ""); err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("catalog: requeueing a fetch", "job", j.ID, "err", err)
		}
		return
	}
	// Cancelled: the job says so already. One that saved its song before the cancel landed goes on
	// as done (the job stays cancelled): the bundle is in the music folder, and a replace left
	// half done would leave it there unlinked.
	active, _, aerr := index.ActiveJob(ctx, c.DB, index.JobDownload, "", j.CatalogID)
	cancelled := aerr == nil && active.ID != j.ID
	if cancelled && err != nil {
		slog.Info("catalog: fetch cancelled", "job", j.ID, "entry", j.CatalogID)
		return
	}
	status, msg := index.JobDone, ""
	missing, unavailable := errors.AsType[notFound](err)
	switch {
	case err == nil:
		// Queued before the entry gets its song, so it goes from fetching straight to upgrading. A
		// single Get's upgrade goes ahead of a pack's too.
		if c.AI != nil {
			_, err = c.AI.Enqueue(ctx, songID, j.Priority > 0)
		}
		_, linkErr := c.DB.ExecContext(ctx, `UPDATE catalog SET song_id = ?, unavailable = 0, error = '' WHERE id = ?`, songID, j.CatalogID)
		err = errors.Join(err, linkErr)
		if old != "" && old != songID { // the upload the user picked replaces the entry's song
			err = errors.Join(err, RemoveSong(ctx, c.DB, c.AI, old))
		}
		slog.Info("catalog: fetched", "job", j.ID, "entry", j.CatalogID, "song", songID)
	case unavailable:
		status, msg = index.JobFailed, string(missing)
		_, err = c.DB.ExecContext(ctx, `UPDATE catalog SET unavailable = 1, error = ? WHERE id = ?`, msg, j.CatalogID)
		slog.Info("catalog: unavailable", "job", j.ID, "entry", j.CatalogID, "why", msg)
	case !library.Reachable(ctx, c.DB, dir): // e.g. the drive was unplugged mid-fetch: not a try
		waits(j, folderOffline, err, index.Release(ctx, c.DB, j.ID, folderOffline))
		return
	case errors.Is(fetchCtx.Err(), context.DeadlineExceeded):
		status, msg = index.JobFailed, "Fetching this song took longer than 10 minutes."
		slog.Warn("catalog: fetch timed out", "job", j.ID, "entry", j.CatalogID, "err", err)
		err = nil
	case transient(err) && j.Attempts < 2: // once: the first claim is attempt 1
		why := sentence(err) + " Encore tries again in 5 minutes."
		waits(j, why, err, index.Requeue(ctx, c.DB, j.ID, time.Now().Add(retryAfter), why, false))
		return
	default:
		status, msg = index.JobFailed, sentence(err)
		slog.Warn("catalog: fetch failed", "job", j.ID, "entry", j.CatalogID, "err", err)
		err = nil
	}
	if status == index.JobFailed && old != "" { // a failed replace: the entry keeps its song and says why
		_, why := c.DB.ExecContext(ctx, `UPDATE catalog SET error = ? WHERE id = ?`, msg, j.CatalogID)
		err = errors.Join(err, why)
	}
	if video != "" { // tried: the next fetch searches again, unless the user picked another meanwhile
		_, unpick := c.DB.ExecContext(ctx, `UPDATE catalog SET entry = json_remove(entry, '$.videoId')
			WHERE id = ? AND json_extract(entry, '$.videoId') = ?`, j.CatalogID, video)
		err = errors.Join(err, unpick)
	}
	if !cancelled {
		// A failed replace names the song it would have replaced (derive).
		err = errors.Join(err, index.FinishJob(ctx, c.DB, j.ID, status, msg, cmp.Or(songID, old)))
		if p := c.picked(ctx, j.CatalogID); p != "" && p != video { // picked again during this fetch: that one next
			_, again := c.queue(ctx, j.CatalogID, j.Priority)
			err = errors.Join(err, again)
		}
	}
	err = errors.Join(err, c.link(ctx))
	if err != nil {
		slog.Warn("catalog: recording a fetch", "job", j.ID, "err", err)
	}
}

// picked returns the upload the user picked for an entry's next fetch (EnqueueUpload), "" when
// none or when it cannot be read: the fetch then goes as if none was picked, and the pick stays.
func (c *Catalog) picked(ctx context.Context, id string) string {
	var video string
	_ = c.DB.QueryRowContext(ctx, `SELECT COALESCE(json_extract(entry, '$.videoId'), '') FROM catalog WHERE id = ?`, id).Scan(&video)
	return video
}

// decade is a year's decade bucket ("1990s"), as manifests have it.
func decade(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year/10) + "0s"
}

// ftsQuery turns user input into an FTS5 query: each word quoted (so FTS syntax in it is
// literal) and matched as a prefix. As core/index's, which keeps its own unexported.
func ftsQuery(q string) string {
	words := strings.Fields(q)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
	}
	return strings.Join(words, " ")
}

// waits logs a fetch that cause put back in the queue, saying why it waits, and err from putting
// it back.
func waits(j index.Job, why string, cause, err error) {
	slog.Warn("catalog: fetch waits", "job", j.ID, "entry", j.CatalogID, "why", why, "err", cause)
	if err != nil {
		slog.Warn("catalog: requeueing a fetch", "job", j.ID, "err", err)
	}
}

// sentence is what a failed fetch tells the user.
func sentence(err error) string {
	if broke, ok := errors.AsType[failure](err); ok {
		return broke.sentence
	}
	return "Could not fetch this song."
}

// lrclibBusy matches LRCLIB answering that it is overloaded or rate-limiting ("lrclib: 503 ...").
var lrclibBusy = regexp.MustCompile(`lrclib: (429|5\d\d)\b`)

// youTubeBusy are the sentences sources.Explain gives YouTube's rate limit and bot check.
var youTubeBusy = []string{sources.Explain(errors.New("HTTP Error 429")), sources.Explain(errors.New("not a bot"))}

// transient reports whether a fetch broke on network trouble that may pass: no connection, LRCLIB
// overloaded, or YouTube rate-limiting or checking for bots.
func transient(err error) bool {
	_, network := errors.AsType[net.Error](err)
	return network || lrclibBusy.MatchString(err.Error()) || slices.Contains(youTubeBusy, sources.Explain(err))
}
