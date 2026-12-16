package lyrics

import (
	"cmp"
	"context"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Record is one LRCLIB record with synced lyrics.
type Record struct {
	ID                           string // LRCLIB id, decimal
	TrackName, ArtistName, Album string
	DurationMs                   int64
	Synced                       string  // LRC text
	Words                        *Lyrics // from lyricsfile when hasWordSync, else nil
	Language                     string  // lyricsfile metadata.language, "" if none
	Lines                        int     // synced lines with text
}

// Cluster is the records of one recording: those within 2 s of its length.
type Cluster struct {
	DurationMs int64
	Votes      int
	Records    []Record // best first
}

// clusterGapMs is how far apart two records' lengths may be and still time one recording.
const clusterGapMs = 2000

// wordGapMs is how far an upload's length may be from a word-timed record's for its word timing
// to be kept: the ai-separator CLI keeps word documents as they are, without aligning them.
const wordGapMs = 1000

// consensusLines is how many first line stamps the timing consensus compares.
const consensusLines = 10

// Clusters returns a song's recordings on LRCLIB, most voted first, or ErrNoSyncedLyrics. LRCLIB
// holds a song once per album that carries it, live and edited versions too, so the length most
// records share is the original's. The search also finds the artist's other songs named after
// this one ("Perfect Duet", "Perfect Symphony"), so only records of the very title count, when
// there are any, and none from karaoke compilations, which re-record the song to their own
// timing, when there are others. When the credit finds nothing, it retries with its primary
// artist, then with a free-text search.
func (c *LRCLIB) Clusters(ctx context.Context, title, artist string) ([]Cluster, error) {
	artists := SplitArtists(artist)
	queries := []url.Values{{"track_name": {title}, "artist_name": {artist}}}
	if len(artists) > 1 {
		queries = append(queries, url.Values{"track_name": {title}, "artist_name": {artists[0]}})
	}
	queries = append(queries, url.Values{"q": {title + " " + artists[0]}})
	var records []Record
	for _, q := range queries {
		results, err := c.search(ctx, q)
		if err != nil {
			return nil, err
		}
		if records = syncedRecords(results); len(records) > 0 {
			break
		}
	}
	if len(records) == 0 {
		return nil, ErrNoSyncedLyrics
	}
	if same := slices.DeleteFunc(slices.Clone(records), func(r Record) bool {
		return !strings.EqualFold(CleanTitle(r.TrackName), CleanTitle(title))
	}); len(same) > 0 {
		records = same
	}
	if own := slices.DeleteFunc(slices.Clone(records), func(r Record) bool {
		return strings.Contains(strings.ToLower(r.Album), "karaoke")
	}); len(own) > 0 {
		records = own
	}
	var clusters []Cluster
	for len(records) > 0 {
		// The length most remaining records share is the next recording; taking its records out
		// before the next vote keeps one in between from counting twice.
		center, votes := 0, 0
		for i, r := range records {
			n := 0
			for _, o := range records {
				if abs(o.DurationMs-r.DurationMs) <= clusterGapMs {
					n++
				}
			}
			if n > votes {
				center, votes = i, n
			}
		}
		ms := records[center].DurationMs
		in := slices.DeleteFunc(slices.Clone(records), func(r Record) bool { return abs(r.DurationMs-ms) > clusterGapMs })
		records = slices.DeleteFunc(records, func(r Record) bool { return abs(r.DurationMs-ms) <= clusterGapMs })
		clusters = append(clusters, Cluster{DurationMs: ms, Votes: len(in), Records: rankRecords(in)})
	}
	return clusters, nil
}

// rankRecords orders one recording's records: word-timed first, then those closest to the
// consensus timing (the mean distance of their first line stamps from the median of all), then
// those with the most lines.
func rankRecords(records []Record) []Record {
	stamps := make([][]int64, len(records))
	for i, r := range records {
		for _, l := range ParseLRC(r.Synced, 0).Lines[:min(r.Lines, consensusLines)] {
			stamps[i] = append(stamps[i], *l.StartMs)
		}
	}
	var median []int64
	for n := range consensusLines {
		var at []int64
		for _, s := range stamps {
			if n < len(s) {
				at = append(at, s[n])
			}
		}
		if at == nil {
			break
		}
		slices.Sort(at)
		median = append(median, (at[(len(at)-1)/2]+at[len(at)/2])/2)
	}
	type scored struct {
		Record
		gap float64
	}
	all := make([]scored, len(records))
	for i, s := range stamps {
		var sum int64
		for n, ms := range s { // a record with fewer lines compares on what it has
			sum += abs(ms - median[n])
		}
		all[i] = scored{records[i], float64(sum) / float64(len(s))}
	}
	slices.SortStableFunc(all, func(a, b scored) int {
		if (a.Words == nil) != (b.Words == nil) {
			if a.Words != nil {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.gap, b.gap), cmp.Compare(b.Lines, a.Lines))
	})
	for i, s := range all {
		records[i] = s.Record
	}
	return records
}

// For returns the record of the cluster whose lyrics suit an upload uploadMs long, and those
// lyrics: the best word-timed record within 1 s of it, else the best record within 1 s, else the
// best one, as line-timed lyrics. A cluster spans 4 s, so its best record may be another edit.
func (c Cluster) For(uploadMs int64) (Record, *Lyrics) {
	near := func(r Record) bool { return abs(r.DurationMs-uploadMs) <= wordGapMs }
	if i := slices.IndexFunc(c.Records, func(r Record) bool { return r.Words != nil && near(r) }); i >= 0 {
		return c.Records[i], c.Records[i].Words
	}
	r := c.Records[0]
	if i := slices.IndexFunc(c.Records, near); i >= 0 {
		r = c.Records[i]
	}
	return r, Parse(r.Synced, uploadMs)
}

// Record returns one LRCLIB record (GET /api/get/{id}), or ErrNoSyncedLyrics when LRCLIB has no
// such record or it has no synced lyrics.
func (c *LRCLIB) Record(ctx context.Context, id string) (Record, error) {
	var r result
	if err := c.get(ctx, "/api/get/"+url.PathEscape(id), &r); err != nil {
		return Record{}, err
	}
	records := syncedRecords([]result{r})
	if len(records) == 0 {
		return Record{}, ErrNoSyncedLyrics
	}
	return records[0], nil
}

// SearchAny runs a free-text search and returns its synced records, at most limit of them when
// limit is positive.
func (c *LRCLIB) SearchAny(ctx context.Context, q string, limit int) ([]Record, error) {
	results, err := c.search(ctx, url.Values{"q": {q}})
	if err != nil {
		return nil, err
	}
	records := syncedRecords(results)
	if limit > 0 && len(records) > limit {
		records = records[:limit]
	}
	return records, nil
}

// syncedRecords returns the results that hold synced lines and are not instrumental, as Records.
func syncedRecords(results []result) []Record {
	var records []Record
	for _, r := range results {
		lrc := ParseLRC(r.SyncedLyrics, 0)
		if r.Instrumental || lrc == nil {
			continue
		}
		rec := Record{
			ID: strconv.FormatInt(r.ID, 10), TrackName: r.TrackName, ArtistName: r.ArtistName, Album: r.AlbumName,
			DurationMs: int64(math.Round(r.Duration * 1000)), Synced: r.SyncedLyrics, Lines: len(lrc.Lines),
		}
		if rec.Album == "null" { // as some uploads name an unknown album
			rec.Album = ""
		}
		if r.Lyricsfile != "" {
			// A broken word document still leaves the record's LRC usable.
			if words, language, err := ParseLyricsfile(r.Lyricsfile, rec.DurationMs); err == nil {
				rec.Language = language
				if r.HasWordSync {
					rec.Words = words
				}
			}
		}
		records = append(records, rec)
	}
	return records
}

// lyricsfile is the part of an LRCLIB lyricsfile Encore reads; other keys (singers) are ignored.
type lyricsfile struct {
	Metadata struct {
		Language string `yaml:"language"`
	} `yaml:"metadata"`
	Lines []struct {
		Text    string           `yaml:"text"`
		StartMs int64            `yaml:"start_ms"`
		EndMs   int64            `yaml:"end_ms"`
		Words   []lyricsfileWord `yaml:"words"`
	} `yaml:"lines"`
}

type lyricsfileWord struct {
	Text    string `yaml:"text"`
	StartMs int64  `yaml:"start_ms"`
}

// ParseLyricsfile turns an LRCLIB lyricsfile into word-timed lyrics and its language. A word ends
// where the next one starts, the last where its line ends; a line without words is one word. It
// returns nil lyrics when the document has no sung lines.
func ParseLyricsfile(doc string, durationMs int64) (*Lyrics, string, error) {
	var f lyricsfile
	if err := yaml.Unmarshal([]byte(doc), &f); err != nil {
		return nil, "", err
	}
	var lines []Line
	for i, l := range f.Lines {
		text := strings.TrimSpace(l.Text)
		if text == "" {
			continue
		}
		start, end := l.StartMs, l.EndMs
		if end <= start { // no end: the next line's start, else the song's
			if end = durationMs; i+1 < len(f.Lines) {
				end = f.Lines[i+1].StartMs
			}
			end = max(end, start)
		}
		words := slices.DeleteFunc(l.Words, func(w lyricsfileWord) bool { return strings.TrimSpace(w.Text) == "" })
		// A word runs from where it starts in the line to where the next one does, so tokens keep
		// their trailing space and punctuation, as the ai-separator CLI's do, and join back into the line.
		cuts, at := []int{}, 0
		for _, w := range words {
			word := strings.TrimSpace(w.Text)
			n := strings.Index(text[at:], word)
			if n < 0 {
				break
			}
			cuts = append(cuts, at+n)
			at += n + len(word)
		}
		if len(cuts) < len(words) {
			// The words do not spell the line: split tokens at whitespace instead, and show the
			// line the words spell.
			cuts, text = cuts[:0], ""
			for _, w := range words {
				cuts = append(cuts, len(text))
				text += strings.TrimSpace(w.Text) + " "
			}
			text = strings.TrimSpace(text)
		}
		var tokens []Token
		for j, w := range words {
			from, to, wordEnd := cuts[j], len(text), end
			if j == 0 {
				from = 0 // the first word takes what comes before it, as an opening bracket
			}
			if j+1 < len(words) {
				to, wordEnd = cuts[j+1], words[j+1].StartMs
			}
			tokens = append(tokens, Token{Text: text[from:to], StartMs: w.StartMs, EndMs: max(wordEnd, w.StartMs)})
		}
		if tokens == nil {
			tokens = []Token{{Text: text, StartMs: start, EndMs: end}}
		}
		lines = append(lines, timedLine(len(lines), start, end, text, tokens))
	}
	if lines == nil {
		return nil, f.Metadata.Language, nil
	}
	return &Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: lines}, f.Metadata.Language, nil
}

// artistJoins are what join the artists of a credit, as whole words.
var artistJoins = regexp.MustCompile(`(?i)\s*[,&]\s*|\s+[(\[]?(?:feat\.?|ft\.?|featuring|with|x)\s+`)

// SplitArtists splits a credit such as "A feat. B" into its artists, primary first. A credit
// with one artist comes back whole.
func SplitArtists(artist string) []string {
	var artists []string
	for _, a := range artistJoins.Split(artist, -1) {
		if a = strings.Trim(a, " ()[]"); a != "" {
			artists = append(artists, a)
		}
	}
	if artists == nil {
		return []string{strings.TrimSpace(artist)}
	}
	return artists
}

func abs(n int64) int64 { return max(n, -n) }
