package lyrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// line builds a timed line for comparisons.
func line(n int, start, end int64, text string, tokens ...Token) Line {
	return timedLine(n-1, start, end, text, tokens)
}

func TestParseLRC(t *testing.T) {
	got := ParseLRC(`[ar:Toto]
[ti:Africa]
[00:01.5]Tin roofs hum
[00:02.50][00:30.00]  humming   <00:04.50>pebbles
[00:08.000]
[00:10.00]Pip's tin kazoo
[00:40.00]夜空
`, 40500)
	// A line ends after its estimated singing time (120 ms a character, CJK three) unless the
	// next stamp or the song's end comes first.
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "line", Lines: []Line{
		line(1, 1500, 2500, "Tin roofs hum"), // next stamp first
		line(2, 2500, 5340, "humming pebbles", // a word stamp; the last word gets its singing time
			Token{"humming ", 2500, 4500}, Token{"pebbles", 4500, 5340}),
		line(3, 10000, 11800, "Pip's tin kazoo"), // not held to 0:30
		line(4, 30000, 32840, "humming pebbles", // second stamp moves the words along
			Token{"humming ", 30000, 32000}, Token{"pebbles", 32000, 32840}),
		line(5, 40000, 40500, "夜空"), // 720 ms, song ends first
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseLRC =\n%s\nwant\n%s", dump(got), dump(want))
	}
	if ParseLRC("plain words, no stamps", 0) != nil {
		t.Error("ParseLRC returned lyrics for unsynced text")
	}
	if l := ParseLRC("[00:01.00]last", 0); *l.Lines[0].EndMs != 1000+4*msPerChar {
		t.Errorf("last line without a duration ends at %d", *l.Lines[0].EndMs)
	}
}

func TestParseEnhancedLRC(t *testing.T) {
	got := ParseLRC(`[00:01.00]<00:01.00>Hel<00:01.30>lo <00:01.60>world<00:02.40>
[00:03.00]Starts <00:03.50>late, <00:04.00>ends <00:04.20>open
[00:06.00]<00:06.00>next`, 7000)
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: []Line{
		line(1, 1000, 2400, "Hello world", // syllables join; the bare last stamp ends the word
			Token{"Hel", 1000, 1300}, Token{"lo ", 1300, 1600}, Token{"world", 1600, 2400}),
		line(2, 3000, 4680, "Starts late, ends open", // text before the first stamp starts with the line
			Token{"Starts ", 3000, 3500}, Token{"late, ", 3500, 4000}, Token{"ends ", 4000, 4200}, Token{"open", 4200, 4680}),
		line(3, 6000, 6480, "next", Token{"next", 6000, 6480}),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseLRC =\n%s\nwant\n%s", dump(got), dump(want))
	}
}

func TestParsePlain(t *testing.T) {
	got := ParsePlain("[Chorus]\n  Tin   roofs hum \n\n[ar:Toto]\necho\n")
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "plain", Lines: []Line{
		{ID: "l1", Singer: "A", Text: "Tin roofs hum"},
		{ID: "l2", Singer: "A", Text: "echo"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParsePlain = %s", dump(got))
	}
	b, _ := json.Marshal(got.Lines[0])
	if strings.Contains(string(b), "Ms") {
		t.Errorf("plain line has times: %s", b)
	}
	if ParsePlain(" \n[ti:x]\n") != nil {
		t.Error("ParsePlain returned lyrics for no words")
	}
}

func TestParseASS(t *testing.T) {
	got := ParseASS(`[Script Info]
Title: x

[V4+ Styles]
Format: Name, Fontname
Style: Default,Arial

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:05.00,0:00:07.00,Default,,0,0,0,,Plain {\i1}line{\i0}, with comma
Dialogue: 0,0:00:01.00,0:00:03.00,Default,,0,0,0,,{\k50}Hel{\kf30}lo {\k20}{\k40}world\Nagain
Comment: 0,0:00:00.00,0:00:09.00,Default,,0,0,0,,ignored
`)
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "line", Lines: []Line{
		line(1, 1000, 3000, "Hello world again", // \k is centiseconds; an empty \k is a pause
			Token{"Hel", 1000, 1500}, Token{"lo ", 1500, 1800}, Token{"world again", 2000, 2400}),
		line(2, 5000, 7000, "Plain line, with comma"),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseASS =\n%s\nwant\n%s", dump(got), dump(want))
	}
}

func TestParseTellsFormatsApart(t *testing.T) {
	for text, want := range map[string]string{
		"[00:01.00]timed":                    "line",
		"[00:01.00]<00:01.00>word<00:02.00>": "word",
		"[Events]\nDialogue: 0,0:00:01.00,0:00:02.00,D,,0,0,0,,{\\k100}hi": "word",
		"just words": "plain",
		`{"formatVersion":1,"timingGranularity":"word","lines":[{"id":"l1","singer":"A","lane":0,"text":"hi"}]}`: "word",
	} {
		if got := Parse(text, 0); got == nil || got.TimingGranularity != want {
			t.Errorf("Parse(%q) = %s, want %s", text, dump(got), want)
		}
	}
	if Parse("  \n", 0) != nil {
		t.Error("Parse returned lyrics for blank text")
	}
}

func dump(l *Lyrics) string {
	b, _ := json.MarshalIndent(l, "", "  ")
	return string(b)
}

func TestPick(t *testing.T) {
	results := []result{
		{Duration: 204, PlainLyrics: "plain"},
		{Duration: 200, SyncedLyrics: ""},
		{Duration: 300, SyncedLyrics: "far"},
		{Duration: 212, SyncedLyrics: "close"},
		{Duration: 205, SyncedLyrics: "closest"},
	}
	for _, tc := range []struct {
		durationMs int64
		want       string
	}{
		{204000, "closest"},
		{0, "far"},   // length unknown: first synced
		{100000, ""}, // nothing within 15 s
		{299000, "far"},
	} {
		if got := pick(results, tc.durationMs); got != tc.want {
			t.Errorf("pick(%d) = %q, want %q", tc.durationMs, got, tc.want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Toto - Africa (Official HD Video)":           "Toto - Africa",
		"a-ha - Take On Me [Official Video] | 4K":     "a-ha - Take On Me",
		"YOASOBI「アイドル」 Official Music Video":          "YOASOBI「アイドル」 Official Music Video",
		"Queen – Bohemian Rhapsody (Remastered 2011)": "Queen – Bohemian Rhapsody",
	} {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindSearches(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search" || r.URL.Query().Get("track_name") != "Africa" || r.URL.Query().Get("artist_name") != "Toto" || r.UserAgent() == "" {
			t.Errorf("request %s, User-Agent %q", r.URL, r.UserAgent())
		}
		_, _ = w.Write([]byte(`[{"duration":295.0,"syncedLyrics":"[00:01.00]kazoo"}]`))
	}))
	defer srv.Close()
	c := NewLRCLIB("test")
	c.BaseURL = srv.URL
	if lrc, err := c.Find(t.Context(), "Africa", "Toto", 295000); err != nil || lrc != "[00:01.00]kazoo" {
		t.Fatalf("Find = %q, %v", lrc, err)
	}
}

func TestPickFallsBackToPlain(t *testing.T) {
	results := []result{{Duration: 204, PlainLyrics: "plain"}, {Duration: 300, SyncedLyrics: "far"}}
	if got := pick(results, 204000); got != "plain" {
		t.Errorf("pick = %q, want the plain lyrics: the synced ones are another recording", got)
	}
}

func TestParseUltraStar(t *testing.T) {
	header, got, pitch := ParseUltraStar(`#TITLE:Africa
#ARTIST:Toto
#MP3:Toto - Africa.mp3
#BPM:150
#GAP:1000
P1
: 0 2 0 We
: 4 2 2  zip
* 6 4 4  pl~
: 10 2 2 onk
: 12 2 0 ~
- 14
P2
F 20 4 0 Hey!
E
: 99 1 1 after the end
`)
	if header["TITLE"] != "Africa" || header["ARTIST"] != "Toto" || header["MP3"] != "Toto - Africa.mp3" {
		t.Errorf("header = %v", header)
	}
	// A beat is 60000 / (150 * 4) = 100 ms after the 1000 ms gap.
	want := &Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: []Line{
		line(1, 1000, 2400, "We zip plonk", // the "~" note holds "onk"
			Token{"We ", 1000, 1200}, Token{"zip ", 1400, 1600}, Token{"pl", 1600, 2000}, Token{"onk", 2000, 2400}),
		{
			ID: "l2", StartMs: new(int64(3000)), EndMs: new(int64(3400)), Singer: "B", Lane: 1, Text: "Hey!",
			Tokens: []Token{{"Hey!", 3000, 3400}},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ParseUltraStar =\n%s\nwant\n%s", dump(got), dump(want))
	}
	// Every sung note counts, "~" ones too, from middle C (pitch 0); the freestyle "Hey!" is not
	// sung on pitch.
	wantPitch := &Pitch{SampleIntervalMs: 20, VocalRangeMidi: VocalRange{60, 64}, Notes: []Note{
		{1000, 1200, 60, "A", false},
		{1400, 1600, 62, "A", false},
		{1600, 2000, 64, "A", true},
		{2000, 2200, 62, "A", false},
		{2200, 2400, 60, "A", false},
	}}
	if !reflect.DeepEqual(pitch, wantPitch) {
		t.Errorf("pitch =\n%+v\nwant\n%+v", pitch, wantPitch)
	}
	if !IsUltraStar("#TITLE:x\n#BPM:100\n") || IsUltraStar("[00:01.00]#BPM: in a lyric") {
		t.Error("IsUltraStar misreads")
	}
}
