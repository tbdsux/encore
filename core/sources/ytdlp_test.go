package sources

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseSearch(t *testing.T) {
	got, err := parseSearch([]byte(`{"entries":[
		{"id":"FTQbiNvZqaY","title":"Toto - Africa (Official HD Video)","channel":"TotoVEVO","duration":295.0,
		 "thumbnails":[{"url":"https://i.ytimg.com/a.jpg"},{"url":"https://i.ytimg.com/b.jpg"}]},
		{"id":"UCuAXFkgsw1L7xaCfnd5JJOw","title":"A channel"},
		{"id":"-2Uu0J4aYyE","title":"Untitled upload","uploader":"someone"}
	]}`))
	want := []Candidate{
		{ID: "FTQbiNvZqaY", URL: "https://www.youtube.com/watch?v=FTQbiNvZqaY", Title: "Toto - Africa (Official HD Video)", Channel: "TotoVEVO", DurationMs: 295000, ThumbnailURL: "https://i.ytimg.com/b.jpg"},
		{ID: "-2Uu0J4aYyE", URL: "https://www.youtube.com/watch?v=-2Uu0J4aYyE", Title: "Untitled upload", Channel: "someone"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseSearch =\n%+v, %v\nwant\n%+v", got, err, want)
	}
}

func TestValidID(t *testing.T) {
	for id, want := range map[string]bool{
		"FTQbiNvZqaY":  true,
		"-2Uu0J4aYyE":  true, // ids may start with "-": they always follow "--" on the command line
		"short":        false,
		"../../etc/pa": false,
		"FTQbiNvZqa!":  false,
	} {
		if ValidID(id) != want {
			t.Errorf("ValidID(%q) = %v", id, !want)
		}
	}
}

func TestSearchReusesResults(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "yt-dlp")
	script := "#!/bin/sh\necho x >> '" + calls + "'\necho '{\"entries\":[{\"id\":\"FTQbiNvZqaY\",\"title\":\"Africa\"}]}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in for yt-dlp
		t.Fatal(err)
	}
	y := &YtDlp{bin: bin, locks: map[string]*sync.Mutex{}, searches: map[string]search{}}
	for _, q := range []string{"toto  africa", "Toto Africa"} {
		if found, err := y.Search(t.Context(), q, 5); err != nil || len(found) != 1 {
			t.Fatalf("Search(%q) = %v, %v", q, found, err)
		}
	}
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "x") != 1 {
		t.Errorf("yt-dlp ran %d times, want 1: the same search is cached", strings.Count(string(b), "x"))
	}
	y.searches["5:toto africa"] = search{time.Now().Add(-searchTTL), nil}
	if _, err := y.Search(t.Context(), "toto africa", 5); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "x") != 2 {
		t.Error("an expired search was not run again")
	}
}
