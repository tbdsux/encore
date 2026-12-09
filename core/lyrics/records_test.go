package lyrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

// All lyric text here is invented; stamps are synthetic.

// syntheticLRC is n lines five seconds apart from 0:10, all offsetMs late.
func syntheticLRC(offsetMs int64, n int) string {
	var b strings.Builder
	for i := range n {
		ms := 10000 + int64(i)*5000 + offsetMs
		fmt.Fprintf(&b, "[%02d:%02d.%02d]la di\n", ms/60000, ms/1000%60, ms%1000/10)
	}
	return b.String()
}

func record(id int, title, album string, seconds float64, offsetMs int64, lines int) map[string]any {
	return map[string]any{
		"id": id, "trackName": title, "artistName": "The Band", "albumName": album, "duration": seconds,
		"syncedLyrics": syntheticLRC(offsetMs, lines),
	}
}

const wordDoc = `metadata: {language: en}
lines:
  - {text: la di, start_ms: 13000, end_ms: 14000, words: [{text: la, start_ms: 13000}, {text: di, start_ms: 13500}]}
`

// fakeLRCLIB answers searches from answers, keyed by the query string, and logs the queries.
func fakeLRCLIB(t *testing.T, answers map[string]any) (*LRCLIB, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		if r.URL.Path != "/api/search" || r.UserAgent() == "" {
			t.Errorf("request %s, User-Agent %q", r.URL, r.UserAgent())
		}
		_ = json.NewEncoder(w).Encode(answers[r.URL.Query().Encode()])
	}))
	t.Cleanup(srv.Close)
	c := NewLRCLIB("test")
	c.BaseURL = srv.URL
	return c, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(queries) }
}

func TestClusters(t *testing.T) {
	// Shaped like a real song: a 225 s recording on 7 records, a 228 s one on 8.
	var results []map[string]any
	for i, seconds := range []float64{224.7, 225, 225.2, 224.8, 225.4, 224.9, 225.1} {
		results = append(results, record(11+i, "Glow", "Single", seconds, 0, 10))
	}
	words := record(1, "Glow", "First Album", 228, 3000, 12) // word-timed, though timed late
	words["hasWordSync"], words["lyricsfile"] = true, wordDoc
	results = append(results,
		words,
		record(2, "Glow", "null", 227.8, 100, 12),
		record(3, "Glow", "Hits", 228.3, 100, 2), // few lines: compared on those
		record(4, "Glow", "Hits 2", 228.1, 0, 14),
		record(5, "Glow", "Hits 3", 227.9, 0, 12), // as close as 4, fewer lines
		record(6, "Glow", "Hits 4", 228.4, 500, 12),
		record(7, "Glow", "Hits 5", 228.2, 200, 12),
		record(8, "Glow", "Hits 6", 228, 150, 12),
		// Not the song's recordings: none of these may make a cluster.
		record(20, "Glow", "Karaoke Classics", 240, 0, 10),
		record(21, "Glow Reprise", "First Album", 300, 0, 10),
		map[string]any{"id": 22, "trackName": "Glow", "duration": 260, "instrumental": true},
		map[string]any{"id": 23, "trackName": "Glow", "duration": 270, "plainLyrics": "no stamps"},
	)
	c, _ := fakeLRCLIB(t, map[string]any{"artist_name=The+Band&track_name=Glow": results})
	clusters, err := c.Clusters(t.Context(), "Glow", "The Band")
	if err != nil {
		t.Fatal(err)
	}
	type shape struct {
		DurationMs int64
		Votes      int
		IDs        []string
	}
	var got []shape
	for _, cl := range clusters {
		s := shape{cl.DurationMs, cl.Votes, nil}
		for _, r := range cl.Records {
			s.IDs = append(s.IDs, r.ID)
		}
		got = append(got, s)
	}
	// Medians are 125 ms late on the first two lines and 150 ms on the next eight, so 8 is
	// closest, then 3 (on its two lines), 2, 7; 4 and 5 tie and 4 has more lines.
	want := []shape{
		{228000, 8, []string{"1", "8", "3", "2", "7", "4", "5", "6"}},
		{224700, 7, []string{"11", "12", "13", "14", "15", "16", "17"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Clusters = %+v\nwant %+v", got, want)
	}
	best := clusters[0].Records[0]
	if best.Words == nil || best.Words.TimingGranularity != "word" || best.Language != "en" || best.Lines != 12 || best.Album != "First Album" {
		t.Errorf("best record = %+v", best)
	}
	if r := clusters[0].Records[3]; r.Album != "" || r.Words != nil || r.DurationMs != 227800 || r.ArtistName != "The Band" {
		t.Errorf("record 2 = %+v, want no album and no words", r)
	}
}

func TestClustersRetries(t *testing.T) {
	found := []map[string]any{record(1, "Glow", "First Album", 228, 0, 3)}
	c, queries := fakeLRCLIB(t, map[string]any{
		"artist_name=Main+Act&track_name=Glow": found, // the primary artist alone
		"q=Spark+Main+Act":                     found, // free text
		"artist_name=Solo&track_name=Glow":     found, // a one-artist credit
		"artist_name=Main+Act+%26+Guest&track_name=Spark": []map[string]any{
			{"id": 9, "duration": 228, "instrumental": true}, // nothing synced
		},
	})
	for _, tc := range []struct {
		title, artist string
		queries       []string
		err           error
	}{
		{"Glow", "Main Act feat. Guest", []string{
			"artist_name=Main+Act+feat.+Guest&track_name=Glow", "artist_name=Main+Act&track_name=Glow",
		}, nil},
		{"Spark", "Main Act & Guest", []string{
			"artist_name=Main+Act+%26+Guest&track_name=Spark", "artist_name=Main+Act&track_name=Spark", "q=Spark+Main+Act",
		}, nil},
		{"Glow", "Solo", []string{"artist_name=Solo&track_name=Glow"}, nil},
		{"Hum", "Solo", []string{"artist_name=Solo&track_name=Hum", "q=Hum+Solo"}, ErrNoSyncedLyrics},
	} {
		before := len(queries())
		clusters, err := c.Clusters(t.Context(), tc.title, tc.artist)
		if !errors.Is(err, tc.err) || err == nil && clusters[0].Records[0].ID != "1" {
			t.Errorf("Clusters(%s, %s) = %+v, %v; want %v", tc.title, tc.artist, clusters, err, tc.err)
		}
		if got := queries()[before:]; !slices.Equal(got, tc.queries) {
			t.Errorf("Clusters(%s, %s) asked %q, want %q", tc.title, tc.artist, got, tc.queries)
		}
	}
}

func TestClusterFor(t *testing.T) {
	words := func(id string) *Lyrics { return &Lyrics{TimingGranularity: "word", Lines: []Line{{ID: id}}} }
	edge := Record{ID: "edge", DurationMs: 292000, Synced: syntheticLRC(0, 2), Words: words("edge")}
	line := Record{ID: "line", DurationMs: 294500, Synced: syntheticLRC(0, 2)}
	exact := Record{ID: "exact", DurationMs: 295000, Synced: syntheticLRC(0, 2), Words: words("exact")}
	for _, tc := range []struct {
		records  []Record
		upload   int64
		id, kind string
	}{
		{[]Record{edge, line, exact}, 295000, "exact", "word"}, // the best record is 3 s off: the upload's own
		{[]Record{edge, line}, 295000, "line", "line"},         // no word record that long: the one that long
		{[]Record{edge, line}, 292400, "edge", "word"},
		{[]Record{edge, line}, 290500, "edge", "line"}, // none within 1 s: the best, line-timed
	} {
		r, doc := Cluster{DurationMs: 294000, Records: tc.records}.For(tc.upload)
		if r.ID != tc.id || doc == nil || doc.TimingGranularity != tc.kind || tc.kind == "word" && doc != r.Words {
			t.Errorf("For(%d) over %d records = %s with %v, want %s, %s-timed", tc.upload, len(tc.records), r.ID, doc, tc.id, tc.kind)
		}
	}
}

func TestRecordAndSearchAny(t *testing.T) {
	words := record(42, "Glow", "First Album", 228, 0, 3)
	words["hasWordSync"], words["lyricsfile"] = true, wordDoc
	answers := map[string]any{
		"/api/get/42": words,
		"/api/get/43": map[string]any{"id": 43, "duration": 200, "instrumental": true},
		"/api/search?q=glow+band": []map[string]any{
			record(1, "Glow", "A", 228, 0, 3),
			{"id": 2, "duration": 200, "instrumental": true},
			{"id": 3, "duration": 200, "plainLyrics": "no stamps"},
			record(4, "Glow", "B", 229, 0, 3),
			record(5, "Glow", "C", 230, 0, 3),
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.URL.Path+strings.TrimSuffix("?"+r.URL.RawQuery, "?")]
		if !ok || r.UserAgent() == "" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	defer srv.Close()
	c := NewLRCLIB("test")
	c.BaseURL = srv.URL

	got, err := c.Record(t.Context(), "42")
	if err != nil || got.ID != "42" || got.TrackName != "Glow" || got.DurationMs != 228000 || got.Lines != 3 ||
		got.Words == nil || got.Language != "en" || got.Synced != syntheticLRC(0, 3) {
		t.Errorf("Record(42) = %+v, %v", got, err)
	}
	for _, id := range []string{"43", "44"} { // instrumental; unknown
		if _, err := c.Record(t.Context(), id); !errors.Is(err, ErrNoSyncedLyrics) {
			t.Errorf("Record(%s) = %v, want ErrNoSyncedLyrics", id, err)
		}
	}

	for limit, want := range map[int][]string{2: {"1", "4"}, 0: {"1", "4", "5"}, 10: {"1", "4", "5"}} {
		records, err := c.SearchAny(t.Context(), "glow band", limit)
		var ids []string
		for _, r := range records {
			ids = append(ids, r.ID)
		}
		if err != nil || !slices.Equal(ids, want) {
			t.Errorf("SearchAny(limit %d) = %v, %v; want %v", limit, ids, err, want)
		}
	}
}

func TestParseLyricsfile(t *testing.T) {
	got, language, err := ParseLyricsfile(`version: "1.0"
metadata:
  title: Glow
  artist: The Band
  duration_ms: 10000
  instrumental: false
  language: xx
lines:
  - text: "(Oh) la dee, da"
    start_ms: 1000
    end_ms: 3000
    singer: v1
    words:
      - {text: Oh, start_ms: 1000}
      - {text: la, start_ms: 1500}
      - {text: "dee,", start_ms: 2000}
      - {text: da, start_ms: 2500}
  - text: "loo-ba ba "
    start_ms: 4000
    end_ms: 6000
    words:
      - {text: "loo-", start_ms: 4000}
      - {text: "ba ", start_ms: 4500}
      - {text: ba, start_ms: 5000}
  - {text: "", start_ms: 6500, end_ms: 7000}
  - {text: no words here, start_ms: 7000, end_ms: 8000}
  - text: spelled other
    start_ms: 9000
    words:
      - {text: spelt, start_ms: 9000}
      - {text: differently, start_ms: 9400}
`, 10000)
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: []Line{
		line(1, 1000, 3000, "(Oh) la dee, da", // the opening bracket rides with the first word
			Token{"(Oh) ", 1000, 1500}, Token{"la ", 1500, 2000}, Token{"dee, ", 2000, 2500}, Token{"da", 2500, 3000}),
		line(2, 4000, 6000, "loo-ba ba", // syllables join; spaces stay with the word before
			Token{"loo-", 4000, 4500}, Token{"ba ", 4500, 5000}, Token{"ba", 5000, 6000}),
		line(3, 7000, 8000, "no words here", Token{"no words here", 7000, 8000}),
		line(4, 9000, 10000, "spelt differently", // words that do not spell the line; no end: the song's
			Token{"spelt ", 9000, 9400}, Token{"differently", 9400, 10000}),
	}}
	if err != nil || language != "xx" || !reflect.DeepEqual(got, want) {
		t.Errorf("ParseLyricsfile = %s, %q, %v\nwant\n%s", dump(got), language, err, dump(want))
	}
	if _, _, err := ParseLyricsfile("lines: [", 0); err == nil {
		t.Error("ParseLyricsfile read a broken document")
	}
	if got, language, err := ParseLyricsfile("metadata: {language: xx, instrumental: true}\n", 0); got != nil || language != "xx" || err != nil {
		t.Errorf("ParseLyricsfile(no lines) = %s, %q, %v", dump(got), language, err)
	}
}

func TestSplitArtists(t *testing.T) {
	for credit, want := range map[string][]string{
		"Solo":                     {"Solo"},
		" Solo ":                   {"Solo"},
		"Main Act feat. Guest":     {"Main Act", "Guest"},
		"Main Act FEAT Guest":      {"Main Act", "Guest"},
		"Main Act ft. Guest & Two": {"Main Act", "Guest", "Two"},
		"Main Act Featuring Guest": {"Main Act", "Guest"},
		"Main Act (feat. Guest)":   {"Main Act", "Guest"},
		"Main Act, Guest":          {"Main Act", "Guest"},
		"Main Act x Guest":         {"Main Act", "Guest"},
		"Main Act X Guest":         {"Main Act", "Guest"},
		"Main Act with Guest":      {"Main Act", "Guest"},
		"Daft Duo":                 {"Daft Duo"}, // "ft" inside a word
		"Bill Withers":             {"Bill Withers"},
		"Malcolm X":                {"Malcolm X"}, // "x" between artists only
		"":                         {""},
	} {
		if got := SplitArtists(credit); !slices.Equal(got, want) {
			t.Errorf("SplitArtists(%q) = %q, want %q", credit, got, want)
		}
	}
}
