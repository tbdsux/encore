package catalog

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// online is what a fetch needs of sources.YtDlp.
type online interface {
	Available() bool
	Info(ctx context.Context, id string) (sources.Track, error)
	Search(ctx context.Context, q string, limit int) ([]sources.Candidate, error)
	Audio(ctx context.Context, id string) (string, error)
	Forget(id string)
}

// records is what the catalog needs of lyrics.LRCLIB.
type records interface {
	Clusters(ctx context.Context, title, artist string) ([]lyrics.Cluster, error)
	Record(ctx context.Context, id string) (lyrics.Record, error)
	SearchAny(ctx context.Context, q string, limit int) ([]lyrics.Record, error)
}

// notFound is a fetch that found nothing to save; the entry becomes unavailable, with the
// sentence as its error.
type notFound string

func (e notFound) Error() string { return string(e) }

const (
	noLyrics notFound = "LRCLIB has no synced lyrics for this song."
	noUpload notFound = "No upload of the original recording matches the length of its synced lyrics."
)

// failure is a fetch that broke: the sentence is for the user, the error for the log.
type failure struct {
	sentence string
	err      error
}

func (f failure) Error() string { return f.sentence + " " + f.err.Error() }
func (f failure) Unwrap() error { return f.err }

// maxTries is how many ranked uploads a fetch downloads before it gives up.
const maxTries = 3

// resolve fetches a catalog entry into dir: the upload of its original recording (or video, the
// one the user picked) and the synced lyrics LRCLIB timed to that recording, saved together as a
// .ksong bundle and indexed. It returns the song's id.
func (c *Catalog) resolve(ctx context.Context, id, dir, video string) (string, error) {
	var title, artist string
	var entry []byte
	if err := c.DB.QueryRowContext(ctx, `SELECT title, artist, entry FROM catalog WHERE id = ?`, id).Scan(&title, &artist, &entry); err != nil {
		return "", failure{"This song is no longer in the catalog.", err}
	}
	var d stored
	if err := json.Unmarshal(entry, &d); err != nil {
		return "", err
	}
	clusters, err := c.clusters(ctx, title, artist, d.LrclibID)
	if errors.Is(err, lyrics.ErrNoSyncedLyrics) {
		return "", noLyrics
	}
	if err != nil {
		return "", failure{"Could not reach LRCLIB for the lyrics.", err}
	}
	var i int
	var ranked []sources.Candidate
	if video != "" {
		if ranked, err = c.upload(ctx, video); err != nil {
			return "", err
		}
		for j, cl := range clusters { // the recording closest in length to the user's pick
			if abs(cl.DurationMs-ranked[0].DurationMs) < abs(clusters[i].DurationMs-ranked[0].DurationMs) {
				i = j
			}
		}
	} else {
		i, ranked, err = pickUpload(clusters, title, artist, func(q string) ([]sources.Candidate, error) {
			return c.online.Search(ctx, q, 10)
		})
	}
	if err != nil {
		return "", err
	}
	for _, pick := range ranked[:min(maxTries, len(ranked))] {
		// An upload already saved (Save Offline names it after YouTube's metadata) is linked: a
		// second bundle would share its song id, and scans would swap the index between the two.
		saved, linkErr := index.SongBySource(ctx, c.DB, sources.WatchURL(pick.ID))
		if linkErr == nil {
			return saved, nil
		}
		if !errors.Is(linkErr, sql.ErrNoRows) {
			return "", failure{"Could not read the library.", linkErr}
		}
		audio, audioErr := c.online.Audio(ctx, pick.ID)
		if audioErr != nil { // e.g. a video blocked in this country: the next upload may play
			err = failure{cmp.Or(sources.Explain(audioErr), "Could not fetch this song's audio."), audioErr}
			if ctx.Err() != nil {
				break
			}
			continue
		}
		return c.save(ctx, dir, title, artist, d.details, pick, audio, clusters[i])
	}
	return "", err
}

// upload looks up the upload the user picked, as the only one to fetch.
func (c *Catalog) upload(ctx context.Context, id string) ([]sources.Candidate, error) {
	t, err := c.online.Info(ctx, id)
	if err != nil {
		return nil, failure{cmp.Or(sources.Explain(err), "Could not look up the upload you picked."), err}
	}
	if t.Duration <= 0 {
		return nil, failure{"The upload you picked has no length: live streams can't be saved.", errors.New("no duration")}
	}
	return []sources.Candidate{{ID: id, URL: sources.WatchURL(id), Title: t.Title, Channel: t.Channel, DurationMs: int64(t.Duration * 1000)}}, nil
}

func abs(n int64) int64 { return max(n, -n) }

// clusters returns the LRCLIB recordings of an entry's song, in the order to try them: for a user
// entry the record the user picked first, then the song's recordings, most voted first.
func (c *Catalog) clusters(ctx context.Context, title, artist, lrclibID string) ([]lyrics.Cluster, error) {
	var picked []lyrics.Cluster
	if lrclibID != "" {
		r, err := c.lrclib.Record(ctx, lrclibID)
		if err != nil {
			return nil, err
		}
		picked = []lyrics.Cluster{{DurationMs: r.DurationMs, Votes: 1, Records: []lyrics.Record{r}}}
	}
	clusters, err := c.lrclib.Clusters(ctx, title, artist)
	if errors.Is(err, lyrics.ErrNoSyncedLyrics) && picked != nil {
		err = nil
	}
	return append(picked, clusters...), err
}

// save saves a downloaded upload with the lyrics of its recording's record that suits it
// (Cluster.For) into dir as a bundle, indexes it and returns its id.
func (c *Catalog) save(ctx context.Context, dir, title, artist string, d details, pick sources.Candidate, audio string, cluster lyrics.Cluster) (string, error) {
	r, doc := cluster.For(pick.DurationMs)
	path, err := library.SaveBundle(ctx, dir, artist+" - "+title+" ["+pick.ID+"]", library.NewSong{
		Title: title, Artist: artist, DurationMs: pick.DurationMs, Source: sources.WatchURL(pick.ID), Audio: audio,
		Lyrics: doc, LyricsSource: library.LyricsSource{Provider: "lrclib", ID: r.ID}, Duet: d.Duet,
		Album: r.Album, Year: d.Year, Genres: d.Genres,
	})
	if err != nil {
		return "", failure{"Could not save this song into the music folder.", err}
	}
	// Once in the music folder it is in the library: a cancel landing now must not leave it unindexed.
	songID, err := library.IndexBundle(context.WithoutCancel(ctx), c.DB, path)
	if err != nil {
		return "", failure{"Could not add this song to the library.", err}
	}
	c.online.Forget(pick.ID) // the bundle holds its own copy
	return songID, nil
}

// searches are the online searches for an entry's upload, run in order until one finds it.
func searches(title, artist string) []string {
	return []string{artist + " - " + title, artist + " " + title + " audio"}
}

// pickUpload picks the uploads to fetch for a song: for each LRCLIB recording in order, the
// results of its searches (each run once) ranked against that recording's length. The first
// recording with any wins; it returns its index and its ranked uploads, best first.
func pickUpload(clusters []lyrics.Cluster, title, artist string, search func(q string) ([]sources.Candidate, error)) (int, []sources.Candidate, error) {
	found, lengths := map[string][]sources.Candidate{}, false
	for i, cluster := range clusters {
		for _, q := range searches(title, artist) {
			cands, ok := found[q]
			if !ok {
				var err error
				if cands, err = search(q); err != nil {
					return 0, nil, failure{cmp.Or(sources.Explain(err), "Online search failed."), err}
				}
				found[q] = cands
				lengths = lengths || slices.ContainsFunc(cands, func(c sources.Candidate) bool { return c.DurationMs > 0 })
			}
			if ranked := rankUploads(cands, title, artist, cluster.DurationMs); len(ranked) > 0 {
				return i, ranked, nil
			}
		}
	}
	if !lengths { // YouTube always has uploads of a catalog song, with lengths: yt-dlp broke
		return 0, nil, failure{"yt-dlp returned no usable results; it may need updating.", errors.New("no search result has a length")}
	}
	return 0, nil, noUpload
}

// rejected are words in an upload's title that mark another recording than the original one.
// "medley" is not one: it would reject every upload of Bill Medley's songs.
var rejected = []string{
	"karaoke", "instrumental", "cover", "live", "remix", "sped up", "slowed", "nightcore", "8d",
	"reverb", "acoustic", "piano version", "extended", "8-bit", "originally performed",
	"in the style of", "made famous", "tribute", "re-recorded", "rerecorded", "re-record", "soundalike",
	"taylor's version", "session", "sessions", "performs", "performed by", "alternative version",
	"alternate version", "behind the scenes", "sneak peek", "top of the pops", "toppop", "432hz",
	"432 hz", "reverse", "mashup",
}

// altered reports whether an upload's title marks another recording than the original song's: it
// has a rejected word the song's own title lacks.
func altered(upload, title string) bool {
	upload, song := words(upload), words(title)
	return slices.ContainsFunc(rejected, func(w string) bool {
		w = words(w)
		return strings.Contains(upload, w) && !strings.Contains(song, w)
	})
}

// maxGapMs is how far an upload's length may be from the synced lyrics' before they drift apart.
const maxGapMs = 2000

var (
	// titleExtra is what LRCLIB adds after some song names ("Song - Remastered 2011", "Song feat.
	// X"), which uploads of the song need not have.
	titleExtra = regexp.MustCompile(`(?i)\s+(?:[-–—]|feat\.?|ft\.?|featuring)\s.*$`)
	// guests are the artists an upload's title adds as guests: "(with X)", "feat. X", "ft. X".
	guests = regexp.MustCompile(`(?i)[(\[]with\s+([^)\]]+)|\b(?:feat\.?|ft\.?|featuring)\s+([^()\[\]|]+)`)
	// creditEnd ends the artists an upload's title names before its song ("A & B - Song").
	creditEnd = regexp.MustCompile(`\s[-–—]\s|:`)
)

// uncredited is a penalty above every bonus, for an upload crediting a guest the catalog does
// not: another version of the song, fetched only when there is no other.
const uncredited = 10

// rankUploads returns the uploads of a song's original recording among search results, best
// first. Each must have every word of the song's title, be by a credited artist (on their channel,
// or named first in its title with no other artist), be as long as the synced lyrics (±2 s), and
// not be a karaoke, cover, live or otherwise altered version. Official channels come first, then
// the closest in length; those adding a guest the catalog does not credit come last.
func rankUploads(cands []sources.Candidate, title, artist string, durationMs int64) []sources.Candidate {
	name := cmp.Or(lyrics.CleanTitle(title), title)
	song, need := words(title), strings.Fields(words(cmp.Or(titleExtra.ReplaceAllString(name, ""), name)))
	names := lyrics.SplitArtists(artist) // "Kenny Rogers & Dolly Parton" has two channels
	// credited reports whether an artist an upload names is one the catalog credits (or part of the
	// song's own title): "Kenny Rogers and Dolly Parton" holds both of them.
	credited := func(a string) bool {
		c := compact(a)
		return c == "" || strings.Contains(song, words(a)) || slices.ContainsFunc(names, func(n string) bool {
			n = compact(n)
			return n != "" && (strings.Contains(c, n) || strings.Contains(n, c))
		})
	}
	type ranked struct {
		sources.Candidate
		score int
		gap   int64
	}
	var found []ranked
	for _, c := range cands {
		gap := c.DurationMs - durationMs
		gap = max(gap, -gap)
		upload := words(c.Title)
		if gap > maxGapMs || altered(c.Title, title) || slices.ContainsFunc(need, func(w string) bool { return !strings.Contains(upload, " "+w+" ") }) {
			continue
		}
		score, channel := 0, c.Channel
		if name, ok := strings.CutSuffix(channel, " - Topic"); ok {
			score, channel = score+4, name
		}
		if name, ok := strings.CutSuffix(channel, "VEVO"); ok {
			score, channel = score+1, name
		}
		switch {
		case slices.ContainsFunc(names, func(n string) bool { n = compact(n); return n != "" && strings.Contains(compact(channel), n) }):
			score += 2
		case !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(upload, words(n)) }),
			slices.ContainsFunc(credits(c.Title), func(a string) bool { return !credited(a) }):
			continue // another artist's song of that name, a cover, or another duet of it
		}
		if strings.Contains(upload, song) {
			score++
		}
		for _, m := range guests.FindAllStringSubmatch(c.Title, -1) {
			if slices.ContainsFunc(lyrics.SplitArtists(m[1]+m[2]), func(a string) bool { return !credited(a) }) {
				score -= uncredited
				break
			}
		}
		found = append(found, ranked{c, score, gap})
	}
	slices.SortStableFunc(found, func(a, b ranked) int { return cmp.Or(b.score-a.score, cmp.Compare(a.gap, b.gap)) })
	uploads := make([]sources.Candidate, len(found))
	for i, f := range found {
		uploads[i] = f.Candidate
	}
	return uploads
}

// credits are the artists an upload's title names before its song ("A & B - Song"), none when
// it has no such part.
func credits(upload string) []string {
	if at := creditEnd.FindStringIndex(upload); at != nil {
		return lyrics.SplitArtists(upload[:at[0]])
	}
	return nil
}

// slug is a catalog entry's id: artist and title lower-cased, accents dropped and every run of
// other characters made one "-" (Céline Dion, My Heart Will Go On: celine-dion-my-heart-will-go-on).
// Names with letters it cannot spell in ASCII (other scripts) get a short hash of the names too,
// so such entries stay apart.
func slug(artist, title string) string {
	var b strings.Builder
	lost, gap := false, false
	for _, r := range artist + " " + title {
		switch r = fold(r); {
		case r == '\'' || r == '’': // don't: dont
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if gap && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			gap = false
		default:
			lost = lost || unicode.IsLetter(r) || unicode.IsDigit(r)
			gap = true
		}
	}
	if lost {
		sum := sha256.Sum256([]byte(artist + "\x00" + title))
		if b.Len() > 0 {
			b.WriteByte('-')
		}
		b.WriteString(hex.EncodeToString(sum[:3]))
	}
	return b.String()
}

// latin1 holds the plain letter of each lower-case Latin-1 letter from U+00E0 on, as NFKD minus
// its marks spells it; '-' marks those with none (æ, ð, ø, þ, and the ÷ sign).
const latin1 = "aaaaaa-ceeeeiiii-nooooo--uuuuy-y"

// fold lower-cases r and drops a Latin-1 letter's accent (É: e).
// shortcut: Latin-1 accents only (other letters fall to slug's hash); use
// golang.org/x/text/unicode/norm's NFKD once the core depends on x/text anyway.
func fold(r rune) rune {
	r = unicode.ToLower(r)
	if r >= 0xE0 && r <= 0xFF && latin1[r-0xE0] != '-' {
		return rune(latin1[r-0xE0])
	}
	return r
}

// words is s folded into its words, each between spaces (" don t stop "), so a Contains on two
// of them matches whole words only. A run of single letters is one word, as "Y.M.C.A." is "YMCA".
func words(s string) string {
	var all []string
	single := false // the last word is a single letter
	for w := range strings.FieldsFuncSeq(strings.Map(fold, s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		r, n := utf8.DecodeRuneInString(w)
		if one := n == len(w) && unicode.IsLetter(r); one && single {
			all[len(all)-1] += w
		} else {
			all, single = append(all, w), one
		}
	}
	return " " + strings.Join(all, " ") + " "
}

// compact is s folded to its letters and digits only ("Guns N' Roses": gunsnroses), to compare
// names that channels spell without spaces.
func compact(s string) string {
	return strings.Map(func(r rune) rune {
		if r = fold(r); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}
