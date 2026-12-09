package sources

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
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

func TestIDFromURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://www.youtube.com/watch?v=FTQbiNvZqaY":        "FTQbiNvZqaY",
		"https://youtu.be/FTQbiNvZqaY?t=3":                   "FTQbiNvZqaY",
		"https://music.youtube.com/watch?v=FTQbiNvZqaY&a=b":  "FTQbiNvZqaY",
		"https://www.youtube.com/watch?v=../../etc/passwd/x": "",
		"not a url %": "",
	} {
		if id, ok := IDFromURL(raw); ok != (want != "") || ok && id != want {
			t.Errorf("IDFromURL(%q) = %q, %v; want %q", raw, id, ok, want)
		}
	}
}

// fakeYtDlp puts a stand-in for yt-dlp that runs script on a PATH of its own.
func fakeYtDlp(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\n"+script), 0o700); err != nil { //nolint:gosec // a test stand-in for yt-dlp
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestSearchReusesResults(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	fakeYtDlp(t, "echo x >> '"+calls+"'\necho '{\"entries\":[{\"id\":\"FTQbiNvZqaY\",\"title\":\"Africa\",\"duration\":295}]}'\n")
	y := NewYtDlp("")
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

	// Results with no lengths (an outdated yt-dlp) are not kept, so an updated one searches again.
	fakeYtDlp(t, "echo x >> '"+calls+"'\necho '{\"entries\":[{\"id\":\"FTQbiNvZqaY\",\"title\":\"Africa\"}]}'\n")
	for range 2 {
		if _, err := y.Search(t.Context(), "toto africa", 10); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "x") != 4 {
		t.Error("a search with no lengths was reused")
	}
}

func TestFetchKeepsAudioAndVideoApart(t *testing.T) {
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	// Writes the -o template with the extension its -f asks for, as yt-dlp would; sed is
	// called by its path, as the fake's PATH has nothing else.
	fakeYtDlp(t, `echo "$@" >> '`+calls+`'
ext=m4a; case "$*" in *"ext=mp4"*) ext=mp4;; esac
while [ "$1" != "-o" ]; do shift; done
out=$(echo "$2" | /usr/bin/sed "s/%(ext)s/$ext/")
echo media > "$out"
`)
	y := NewYtDlp(filepath.Join(dir, "cache"))
	for range 2 {
		video, err := y.Video(t.Context(), "FTQbiNvZqaY")
		if err != nil || filepath.Base(video) != "FTQbiNvZqaY.mp4" {
			t.Fatalf("Video = %q, %v", video, err)
		}
		audio, err := y.Audio(t.Context(), "FTQbiNvZqaY")
		if err != nil || filepath.Base(audio) != "FTQbiNvZqaY.m4a" {
			t.Fatalf("Audio = %q, %v", audio, err)
		}
	}
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "\n") != 2 {
		t.Errorf("yt-dlp ran %d times, want once per file:\n%s", strings.Count(string(b), "\n"), b)
	}
	if _, err := y.Video(t.Context(), "../etc"); err == nil {
		t.Error("Video accepted a bad id")
	}
}

func TestForget(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"FTQbiNvZqaY.m4a", "FTQbiNvZqaY.mp4", "FTQbiNvZqaY.f251.webm.part", "FTQbiNvZqaZ.m4a"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("media"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	y := NewYtDlp(dir)
	y.Forget("FTQbiNvZqaY")
	y.Forget("../../etc") // not an id: nothing happens
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != "FTQbiNvZqaZ.m4a" {
		t.Errorf("cache after Forget = %v, want only the other video's file", entries)
	}
}

func TestForgetWaitsForADownload(t *testing.T) {
	dir := t.TempDir()
	// Writes a partial file, then renames it, as yt-dlp does.
	fakeYtDlp(t, `while [ "$1" != "-o" ]; do shift; done
out=$(echo "$2" | /usr/bin/sed "s/%(ext)s/m4a/")
echo media > "$out.part"; /bin/sleep 0.3; /bin/mv "$out.part" "$out"
`)
	y := NewYtDlp(dir)
	done := make(chan error)
	go func() {
		_, err := y.Audio(t.Context(), "FTQbiNvZqaY")
		done <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "FTQbiNvZqaY.m4a.part")); err == nil {
			break
		}
	}
	y.Forget("FTQbiNvZqaY")
	if err := <-done; err != nil {
		t.Errorf("Audio while forgetting it = %v, want its download to finish", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("cache after Forget = %v, want empty", entries)
	}
}

func TestSweep(t *testing.T) {
	dir := t.TempDir()
	old, now := time.Now().Add(-40*24*time.Hour), time.Now()
	for name, times := range map[string][2]time.Time{ // atime, mtime
		"old.m4a":   {old, old},
		"fresh.m4a": {old, now},
		"read.m4a":  {now, old},
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, times[0], times[1]); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(sub, old, old); err != nil {
		t.Fatal(err)
	}
	Sweep(dir, 30*24*time.Hour)
	Sweep(filepath.Join(dir, "missing"), time.Hour)
	want := map[string]bool{"fresh.m4a": true, "sub": true}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		want["read.m4a"] = true // the system records reads there: a file read lately stays
	}
	entries, _ := os.ReadDir(dir)
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name()] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after Sweep the cache holds %v, want %v", got, want)
	}
}

func TestYtDlpInstalledAfterStartup(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	y := NewYtDlp(t.TempDir())
	_, err := y.Search(t.Context(), "anything", 5)
	if y.Available() || y.Version(t.Context()) != "" || err == nil || Explain(err) == "" {
		t.Fatalf("without yt-dlp: Available = %v, Search error %v (%q)", y.Available(), err, Explain(err))
	}
	calls := filepath.Join(t.TempDir(), "calls")
	fakeYtDlp(t, "echo x >> '"+calls+"'\necho 2026.11.30\n")
	if !y.Available() {
		t.Error("a yt-dlp installed since is not found")
	}
	for range 2 {
		if v := y.Version(t.Context()); v != "2026.11.30" {
			t.Errorf("Version = %q", v)
		}
	}
	if b, _ := os.ReadFile(calls); strings.Count(string(b), "x") != 1 {
		t.Error("Version ran yt-dlp again within its ttl")
	}
	var none *YtDlp
	if none.Available() || none.Version(t.Context()) != "" {
		t.Error("a nil YtDlp is available")
	}
}

func TestExplain(t *testing.T) {
	// Each stderr goes through a failing yt-dlp, so Explain sees what exitDetail keeps of it.
	fakeYtDlp(t, `printf '%s\n' "$FAKE_STDERR" >&2; exit 1`)
	y := NewYtDlp("")
	for _, tc := range []struct{ stderr, want string }{
		{"ERROR: [youtube] FTQbiNvZqaY: Sign in to confirm you’re not a bot. Use --cookies-from-browser", "YouTube wants proof that yt-dlp is not a bot: update yt-dlp, or try again later."},
		{"ERROR: unable to download video data: HTTP Error 429: Too Many Requests", "YouTube is rate-limiting this network: try again later."},
		{"ERROR: [youtube] FTQbiNvZqaY: Video unavailable. This content isn't available, try again later. The current session has been rate-limited by YouTube for up to an hour.", "YouTube is rate-limiting this network: try again later."},
		{"ERROR: [youtube] FTQbiNvZqaY: nsig extraction failed: You may experience throttling", "yt-dlp needs updating: run `brew upgrade yt-dlp` (or `pipx upgrade yt-dlp`)."},
		{"ERROR: [youtube] FTQbiNvZqaY: Unable to extract uploader id", "yt-dlp needs updating: run `brew upgrade yt-dlp` (or `pipx upgrade yt-dlp`)."},
		{"ERROR: [youtube] FTQbiNvZqaY: Requested format is not available. Use --list-formats", "yt-dlp needs updating: run `brew upgrade yt-dlp` (or `pipx upgrade yt-dlp`)."},
		{"ERROR: [youtube] FTQbiNvZqaY: Sign in to confirm your age. This video may be inappropriate", "This video is age-restricted."},
		{"ERROR: [youtube] FTQbiNvZqaY: The uploader has not made this video available in your country\nThis video is available in United States.\nYou might want to use a VPN or a proxy server (with --proxy) to workaround.", "This video is blocked in your country."},
		{"ERROR: [youtube] FTQbiNvZqaY: Private video. Sign in if you've been granted access", "This video was removed or is private."},
		{"ERROR: [youtube] FTQbiNvZqaY: Video unavailable", "This video was removed or is private."},
		{"ERROR: [youtube] FTQbiNvZqaY: This video has been removed by the uploader", "This video was removed or is private."},
		{"ERROR: something new", ""},
	} {
		t.Setenv("FAKE_STDERR", tc.stderr)
		_, err := y.Info(t.Context(), "FTQbiNvZqaY")
		if got := Explain(err); got != tc.want {
			t.Errorf("Explain(%v) = %q, want %q", err, got, tc.want)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := bin(); Explain(err) != "yt-dlp is not installed: install it with `brew install yt-dlp`." {
		t.Errorf("Explain(%v) = %q", err, Explain(err))
	}
	if Explain(nil) != "" {
		t.Error("Explain(nil) is not empty")
	}
}

func TestToolDirs(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	if got, want := ToolDirs("/usr/bin:/opt/homebrew/bin"), "/usr/bin:/opt/homebrew/bin:/usr/local/bin:/home/me/.local/bin"; got != want {
		t.Errorf("ToolDirs = %q, want %q", got, want)
	}
}
