package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

func TestRankUploads(t *testing.T) {
	const ms = 296000
	for _, tc := range []struct {
		name, title, artist string
		cands               []sources.Candidate
		want                []string // ids, best first
	}{
		{"official channel first", "Africa", "Toto", []sources.Candidate{
			{ID: "lyrics", Title: "Toto - Africa (Lyrics)", Channel: "7clouds", DurationMs: ms},
			{ID: "topic", Title: "Africa", Channel: "Toto - Topic", DurationMs: ms + 1000},
			{ID: "vevo", Title: "Toto - Africa", Channel: "TotoVEVO", DurationMs: ms},
		}, []string{"topic", "vevo", "lyrics"}},
		{"artist channel and VEVO", "Africa", "Toto", []sources.Candidate{
			{ID: "fan", Title: "Toto - Africa", Channel: "Fan Uploads", DurationMs: ms},
			{ID: "vevo", Title: "Toto - Africa", Channel: "TotoVEVO", DurationMs: ms + 2000},
		}, []string{"vevo", "fan"}},
		{"any credited artist's channel", "Islands in the Stream", "Kenny Rogers & Dolly Parton", []sources.Candidate{
			{ID: "lyrics", Title: "Islands In the Stream (Lyrics)", Channel: "7clouds Rock", DurationMs: ms},
			{ID: "dolly", Title: "Islands In the Stream (Official Audio)", Channel: "Dolly Parton", DurationMs: ms},
		}, []string{"dolly"}},
		{"feat. credits", "Paper Moons", "Invented Band feat. Someone Else", []sources.Candidate{
			{ID: "featured", Title: "Paper Moons", Channel: "Someone Else - Topic", DurationMs: ms},
			{ID: "title", Title: "Invented Band - Paper Moons ft. Someone Else", Channel: "uploads", DurationMs: ms},
			{ID: "primary", Title: "Paper Moons", Channel: "InventedBandVEVO", DurationMs: ms},
			{ID: "other", Title: "Paper Moons", Channel: "Different Artist", DurationMs: ms},
		}, []string{"featured", "primary", "title"}},
		{"closest length breaks ties", "Africa", "Toto", []sources.Candidate{
			{ID: "far", Title: "Toto - Africa", Channel: "a", DurationMs: ms - 1500},
			{ID: "near", Title: "Toto - Africa", Channel: "b", DurationMs: ms + 200},
		}, []string{"near", "far"}},
		{"wrong-title Topic upload loses to the right VEVO one", "Africa", "Toto", []sources.Candidate{
			{ID: "rosanna", Title: "Rosanna", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "vevo", Title: "Toto - Africa (Official HD Video)", Channel: "TotoVEVO", DurationMs: ms + 900},
		}, []string{"vevo"}},
		{"another artist's song of that name", "Africa", "Toto", []sources.Candidate{
			{ID: "other", Title: "Africa", Channel: "Someone Else - Topic", DurationMs: ms},
		}, nil},
		{"soundalike covers rejected", "Africa", "Toto", []sources.Candidate{
			{ID: "performed", Title: "Africa (Originally Performed by Toto)", Channel: "The Toto Tribute Crew - Topic", DurationMs: ms},
			{ID: "style", Title: "Toto - Africa (In the Style of Toto)", Channel: "Toto Tributes", DurationMs: ms},
			{ID: "famous", Title: "Toto - Africa (Made Famous by Toto)", Channel: "Toto Hits", DurationMs: ms},
			{ID: "tribute", Title: "Toto - Africa - Tribute", Channel: "Toto Tribute Band", DurationMs: ms},
			{ID: "alike", Title: "Toto - Africa (Soundalike)", Channel: "Toto Sounds", DurationMs: ms},
		}, nil},
		{"Re-Recorded loses to the official upload", "Africa", "Toto", []sources.Candidate{
			{ID: "rerec", Title: "Africa (Re-Recorded)", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "rerec2", Title: "Africa (Rerecorded 2024)", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "official", Title: "Toto - Africa (Official Audio)", Channel: "Toto", DurationMs: ms + 1500},
		}, []string{"official"}},
		{"altered versions rejected", "Africa", "Toto", []sources.Candidate{
			{ID: "karaoke", Title: "Toto - Africa (Karaoke Version)", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "live", Title: "Toto – Africa (LIVE in Amsterdam)", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "sped", Title: "africa - sped up", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "8bit", Title: "Africa 8-Bit", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "8d", Title: "Africa (8D Audio)", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "ok", Title: "Africa (Remastered)", Channel: "Toto", DurationMs: ms},
		}, []string{"ok"}},
		{"re-recordings, sessions, TV and other versions rejected", "Africa", "Toto", []sources.Candidate{
			{ID: "tv", Title: "Africa (Taylor's Version)", Channel: "Toto", DurationMs: ms},
			{ID: "rerec", Title: "Toto - Africa (Re-Record)", Channel: "Toto", DurationMs: ms},
			{ID: "session", Title: "Toto - Africa (Sessions @ AOL 2004)", Channel: "Toto", DurationMs: ms},
			{ID: "performs", Title: "Toto Performs 'Africa' at the Stadium", Channel: "Stadium", DurationMs: ms},
			{ID: "band", Title: "Toto - Africa performed by The Rock Show", Channel: "Rock Show", DurationMs: ms},
			{ID: "alt", Title: "Toto - Africa (Alternative Version)", Channel: "Toto", DurationMs: ms},
			{ID: "alt2", Title: "Toto - Africa (Alternate Version)", Channel: "Toto", DurationMs: ms},
			{ID: "bts", Title: "africa - video (behind the scenes sneak peek)", Channel: "Toto", DurationMs: ms},
			{ID: "totp", Title: "Toto - Africa [Top Of The Pops 1983]", Channel: "Toto", DurationMs: ms},
			{ID: "toppop", Title: "Toto - Africa (1983) • TopPop", Channel: "TopPop", DurationMs: ms},
			{ID: "hz", Title: "Toto Africa 432hz", Channel: "Toto", DurationMs: ms},
			{ID: "reverse", Title: "Toto - Africa (reverse)", Channel: "Toto", DurationMs: ms},
			{ID: "mashup", Title: "Toto - Africa (Mashup)", Channel: "Toto", DurationMs: ms},
			{ID: "ok", Title: "Toto - Africa (Official Audio)", Channel: "Fan Uploads", DurationMs: ms},
		}, []string{"ok"}},
		{"an uncredited guest comes last", "Africa", "Toto", []sources.Candidate{
			{ID: "with", Title: "Toto - Africa (with Someone Else) [Audio]", Channel: "Toto - Topic", DurationMs: ms},
			{ID: "ft", Title: "Toto - Africa ft. Someone Else", Channel: "Toto", DurationMs: ms},
			{ID: "plain", Title: "Toto - Africa (Vertical Video)", Channel: "Fan Uploads", DurationMs: ms + 1000},
		}, []string{"plain", "with", "ft"}},
		{"another duet of the song", "Paper Moons", "Invented Band & Glim Torva", []sources.Candidate{
			{ID: "other", Title: "Glim Torva & Zorp Quill - Paper Moons", Channel: "uploads", DurationMs: ms},
			{ID: "and", Title: "Invented Band and Glim Torva - Paper Moons", Channel: "uploads", DurationMs: ms + 500},
			{ID: "one", Title: "Glim Torva: Paper Moons", Channel: "uploads", DurationMs: ms + 900},
		}, []string{"and", "one"}},
		{"letters with or without dots", "Y.M.C.A.", "Village People", []sources.Candidate{
			{ID: "tv", Title: "Village People - Y.M.C.A. (1978) Tv", Channel: "Disco", DurationMs: ms + 2000},
			{ID: "plain", Title: "Village People - YMCA (Original Version 1978)", Channel: "Hits", DurationMs: ms},
		}, []string{"plain", "tv"}},
		{"what LRCLIB adds to a title", "Bohemian Rhapsody - Remastered 2011", "Queen", []sources.Candidate{
			{ID: "official", Title: "Queen – Bohemian Rhapsody (Official Video Remastered)", Channel: "Queen Official", DurationMs: ms},
			{ID: "topic", Title: "Bohemian Rhapsody", Channel: "Queen - Topic", DurationMs: ms},
		}, []string{"topic", "official"}},
		{"a credit LRCLIB adds to a title", "Paper Moons feat. Glim Torva", "Invented Band", []sources.Candidate{
			{ID: "topic", Title: "Paper Moons", Channel: "Invented Band - Topic", DurationMs: ms},
		}, []string{"topic"}},
		{"a word the song's title has is fine", "Live Forever", "Oasis", []sources.Candidate{
			{ID: "song", Title: "Oasis - Live Forever", Channel: "Oasis - Topic", DurationMs: ms},
		}, []string{"song"}},
		{"only whole words count", "Africa", "Toto", []sources.Candidate{
			{ID: "song", Title: "Toto - Africa (Delivered remaster)", Channel: "x", DurationMs: ms},
			{ID: "part", Title: "Toto - Africana", Channel: "Toto - Topic", DurationMs: ms},
		}, []string{"song"}},
		{"too far off in length", "Africa", "Toto", []sources.Candidate{
			{ID: "video", Title: "Toto - Africa (Official Video)", Channel: "Toto - Topic", DurationMs: ms + 2001},
			{ID: "unknown", Title: "Toto - Africa", Channel: "Toto - Topic"},
		}, nil},
	} {
		var got []string
		for _, c := range rankUploads(tc.cands, tc.title, tc.artist, ms) {
			got = append(got, c.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: ranked %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPickUpload(t *testing.T) {
	clusters := []lyrics.Cluster{{DurationMs: 228000, Votes: 8}, {DurationMs: 225000, Votes: 7}}
	found := map[string][]sources.Candidate{
		"Toto - Africa":      {{ID: "video", Title: "Toto - Africa (Official Video)", Channel: "TotoVEVO", DurationMs: 260000}},
		"Toto Africa audio":  {{ID: "album", Title: "Africa", Channel: "Toto - Topic", DurationMs: 225500}},
		"Toto - Rosanna":     {{ID: "rosanna", Title: "Rosanna", Channel: "Toto - Topic", DurationMs: 228000}},
		"Toto Rosanna audio": {{ID: "rosanna", Title: "Rosanna"}},
	}
	var searched []string
	search := func(q string) ([]sources.Candidate, error) {
		searched = append(searched, q)
		return found[q], nil
	}
	if i, ranked, err := pickUpload(clusters, "Africa", "Toto", search); err != nil || i != 1 || len(ranked) != 1 || ranked[0].ID != "album" {
		t.Errorf("pickUpload = %d, %+v, %v; want the second recording's upload", i, ranked, err)
	}
	if want := []string{"Toto - Africa", "Toto Africa audio"}; !slices.Equal(searched, want) {
		t.Errorf("searched %q, want each search once: %q", searched, want)
	}
	if _, _, err := pickUpload(clusters[:1], "Africa", "Toto", search); !errors.Is(err, noUpload) {
		t.Errorf("pickUpload without a matching upload = %v, want %v", err, noUpload)
	}
	if _, _, err := pickUpload(clusters, "Rosanna", "Toto", func(string) ([]sources.Candidate, error) {
		return []sources.Candidate{{ID: "x", Title: "Rosanna"}}, nil
	}); err == nil || sentence(err) != "yt-dlp returned no usable results; it may need updating." {
		t.Errorf("pickUpload on results without lengths = %v", err)
	}
}

// resolution is what TestCatalogResolves found for a pack entry, as testdata/resolves.json keeps
// it: metadata only, never lyrics.
type resolution struct {
	ID       string                         `json:"id"`
	Title    string                         `json:"title"`
	Artist   string                         `json:"artist"`
	Clusters []recording                    `json:"clusters,omitempty"`
	Searches map[string][]sources.Candidate `json:"searches,omitempty"` // as pickUpload ran them
	Pick     string                         `json:"pick,omitempty"`     // the upload's id
	Channel  string                         `json:"channel,omitempty"`
	GapMs    int64                          `json:"gapMs,omitempty"`   // its length minus its recording's
	Cluster  int                            `json:"cluster,omitempty"` // its recording's index
	Reason   string                         `json:"reason,omitempty"`  // why nothing was picked
}

// recording is a lyrics.Cluster without its lyrics.
type recording struct {
	DurationMs int64       `json:"durationMs"`
	Votes      int         `json:"votes"`
	Records    []lrcRecord `json:"records"`
}

// lrcRecord is a lyrics.Record without its lyrics.
type lrcRecord struct {
	ID         string `json:"id"`
	DurationMs int64  `json:"durationMs"`
	Lines      int    `json:"lines"`
	WordSync   bool   `json:"wordSync,omitempty"`
}

// resolvesFile is where TestCatalogResolves writes what it found.
const resolvesFile = "testdata/resolves.json"

// keptWords are the words of upload titles testdata keeps besides their song's artist and title:
// those rankUploads reads (rejected marks, guest credits) and the usual labels.
var keptWords = words(strings.Join(rejected, " ") + " with feat ft featuring x official video audio lyrics lyric music hd")

// redactLyrics replaces every word of an upload title that is not its song's artist or title, a
// kept word or a single letter with "redacted": some uploads quote lyrics, of their song or of
// another, and testdata keeps none. What rankUploads decides on the title stays the same.
func redactLyrics(upload, title, artist string) string {
	keep := words(artist+" "+title) + keptWords
	var b strings.Builder
	last, start := 0, -1
	for i, r := range upload + " " {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		// a lone Latin letter carries nothing, but one Hangul or Han character can be a whole word
		if w := upload[max(start, 0):i]; start >= 0 && (utf8.RuneCountInString(w) > 1 || unicode.IsLetter([]rune(w)[0]) && !unicode.Is(unicode.Latin, []rune(w)[0])) && !strings.Contains(keep, words(w)) {
			b.WriteString(upload[last:start] + "redacted")
			last = i
		}
		start = -1
	}
	return b.String() + upload[last:]
}

func TestRedactLyrics(t *testing.T) {
	for _, tc := range []struct{ upload, want string }{
		{"Invented Band - Fen Dravo (Lyrics) zorp blent quiv", "Invented Band - Fen Dravo (Lyrics) redacted redacted redacted"},
		{`Invented Band - Fen Dravo "Blent Quiv Mallow"`, `Invented Band - Fen Dravo "redacted redacted redacted"`},
		{"Invented Band - Fen Dravo (Live) [Official Video]", "Invented Band - Fen Dravo (Live) [Official Video]"},
		{"Invented Band & Glim Torva - Fen Dravo (feat. Glim Torva) 1999", "Invented Band & redacted redacted - Fen Dravo (feat. redacted redacted) redacted"},
		{"Invented Band - F.E.N. Dravo (Taylor's Version)", "Invented Band - F.E.N. Dravo (Taylor's Version)"},
		{"Invented Band - Fen Dravo \ud55c \uae00 Part 2", "Invented Band - Fen Dravo redacted redacted redacted 2"},
	} {
		if got := redactLyrics(tc.upload, "Fen Dravo", "Invented Band"); got != tc.want {
			t.Errorf("redactLyrics(%q) = %q, want %q", tc.upload, got, tc.want)
		}
	}
}

// Every entry TestCatalogResolves resolved still picks the same upload from the same searches.
func TestPickUploadOnRecordedSearches(t *testing.T) {
	b, err := os.ReadFile(resolvesFile)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no " + resolvesFile + ": run go test -tags network ./catalog -run TestCatalogResolves")
	}
	if err != nil {
		t.Fatal(err)
	}
	var all []resolution
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r.Pick == "" {
			continue
		}
		clusters := make([]lyrics.Cluster, len(r.Clusters))
		for i, c := range r.Clusters {
			clusters[i].DurationMs = c.DurationMs
		}
		i, ranked, err := pickUpload(clusters, r.Title, r.Artist, func(q string) ([]sources.Candidate, error) {
			found, ok := r.Searches[q]
			if !ok {
				return nil, fmt.Errorf("search %q was not recorded", q)
			}
			return found, nil
		})
		if err != nil || ranked[0].ID != r.Pick || i != r.Cluster {
			t.Errorf("%s: picked %+v from recording %d, %v; want %s from recording %d", r.ID, ranked, i, err, r.Pick, r.Cluster)
		}
	}
}

func TestSlug(t *testing.T) {
	for _, tc := range []struct{ artist, title, want string }{
		{"Céline Dion", "My Heart Will Go On", "celine-dion-my-heart-will-go-on"},
		{"Journey", "Don't Stop Believin’", "journey-dont-stop-believin"},
		{"Britney Spears", "...Baby One More Time", "britney-spears-baby-one-more-time"},
		{"Mötley Crüe", "Kickstart My Heart", "motley-crue-kickstart-my-heart"},
		{"AC/DC", "Back in Black", "ac-dc-back-in-black"},
		{"PSY", "강남스타일", "psy-f85f58"},
		{"PSY", "젠틀맨", "psy-6069fa"},
		{"Ærosmith", "Ça", "rosmith-ca-916a59"},
	} {
		if got := slug(tc.artist, tc.title); got != tc.want {
			t.Errorf("slug(%q, %q) = %q, want %q", tc.artist, tc.title, got, tc.want)
		}
	}
}
