package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/sources"
)

var web = fstest.MapFS{
	"index.html":           {Data: []byte("<!doctype html><title>Encore</title>")},
	"assets/app-1.js":      {Data: []byte("console.log(1)")},
	"manifest.webmanifest": {Data: []byte("{}")},
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec
}

func TestSystemInfo(t *testing.T) {
	rec := get(t, New(Options{Version: "1.2.3", Web: web}), "/api/v1/system/info")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["protocolVersion"] != float64(ProtocolVersion) || body["serverVersion"] != "1.2.3" {
		t.Errorf("body = %v", body)
	}
	caps, _ := body["capabilities"].(map[string]any)
	for _, key := range []string{"ytDlpAvailable", "aiWorkerOnline", "lrclibMirrorReady", "hostPinEnabled"} {
		if caps[key] != false {
			t.Errorf("capabilities.%s = %v, want false", key, caps[key])
		}
	}
	if caps["guestDownloadsAllowed"] != true { // with the host PIN off, anyone may save
		t.Errorf("capabilities.guestDownloadsAllowed = %v, want true", caps["guestDownloadsAllowed"])
	}
	if worker, _ := body["aiWorker"].(map[string]any); worker["state"] != ai.StateOff || body["musicFolder"] != false || body["ytDlpVersion"] != nil {
		t.Errorf("without tools: aiWorker %v, musicFolder %v, ytDlpVersion %v", body["aiWorker"], body["musicFolder"], body["ytDlpVersion"])
	}
}

func TestSystemInfoWithTools(t *testing.T) {
	fakeYtDlp(t)
	online := sources.NewYtDlp(t.TempDir())
	runner := ai.NewRunner(nil, []string{"ai-separator"})
	rec := get(t, New(Options{Online: online, Songs: testDB(t), Library: t.TempDir, AI: runner}), "/api/v1/system/info")
	var info SystemInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	worker := runner.Status()
	if !info.Capabilities.YtDlpAvailable || info.YtDlpVersion != "2026.11.01" || !info.MusicFolder ||
		info.AIWorker == nil || *info.AIWorker != worker || info.Capabilities.AIWorkerOnline != (worker.State == ai.StateReady) {
		t.Errorf("system info = %+v, worker %+v", info, info.AIWorker)
	}
}

func TestSystemInfoWorkerAndFolder(t *testing.T) {
	db := testDB(t)
	file := filepath.Join(t.TempDir(), "song.mp3")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// An empty mount point of a drive the index holds songs from is not the music folder.
	unmounted := t.TempDir()
	if err := index.PutSong(t.Context(), db, index.Song{ID: "01JF8Z5Q4N2V7XK3M9T6R8W0YD", Path: filepath.Join(unmounted, "Song.mp3"), Title: "Song", Manifest: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		worker         ai.Status
		dir            string
		online, folder bool
	}{
		{ai.Status{State: ai.StateChecking}, "", false, false},
		{ai.Status{State: ai.StateBroken, Error: "The worker could not start."}, file, false, false},
		{ai.Status{State: ai.StateBroken}, filepath.Join(t.TempDir(), "unplugged"), false, false},
		{ai.Status{State: ai.StateBroken}, unmounted, false, false},
		{ai.Status{State: ai.StateReady, Device: "mps", ModelsMissing: true}, t.TempDir(), true, true},
		{ai.Status{State: ai.StateReady}, filepath.Dir(file), true, true},
	} {
		info := systemInfo(t.Context(), Options{Songs: db, Library: func() string { return tc.dir }}, tc.worker)
		if *info.AIWorker != tc.worker || info.Capabilities.AIWorkerOnline != tc.online || info.MusicFolder != tc.folder {
			t.Errorf("systemInfo(%+v, %q) = %+v, worker %+v", tc.worker, tc.dir, info, info.AIWorker)
		}
	}
	if info := systemInfo(t.Context(), Options{Library: t.TempDir}, ai.Status{}); info.MusicFolder {
		t.Error("a music folder without a library index can't be saved into")
	}
}

// fakeYtDlp puts a stand-in yt-dlp alone on PATH: it knows --version and --dump-json, finds
// Quorple's Zib Zab (fakeLRCLIB's record) for every search, and writes a download (-x for audio,
// else video) where -o says.
func fakeYtDlp(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1" in
--version) echo 2026.11.01; exit ;;
--dump-json) echo '{"title":"Band - Song (Official Video)","channel":"BandVEVO","duration":12}'; exit ;;
--flat-playlist) echo '{"entries":[{"id":"AAAAAAAAAAA","title":"Zib Zab","channel":"Quorple - Topic","duration":200},
	{"id":"BBBBBBBBBBB","title":"Quorple - Zib Zab (Official Video)","channel":"Quorple","duration":201},
	{"id":"CCCCCCCCCCC","title":"Zib Zab (Karaoke Version)","channel":"Sing King","duration":200}]}'; exit ;;
esac
ext=mp4
while [ $# -gt 0 ]; do
	case "$1" in
	-x) ext=m4a ;;
	-o) out=$2 ;;
	esac
	shift
done
echo media > "${out%.%(ext)s}.$ext"
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in for yt-dlp
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestSPA(t *testing.T) {
	h := New(Options{Web: web})
	for _, tc := range []struct {
		path, wantType string
		wantCode       int
	}{
		{"/", "text/html; charset=utf-8", http.StatusOK},
		{"/stage", "text/html; charset=utf-8", http.StatusOK},
		{"/rooms/abc/queue", "text/html; charset=utf-8", http.StatusOK},
		{"/assets", "text/html; charset=utf-8", http.StatusOK}, // a directory: the app, not a listing
		{"/assets/app-1.js", "text/javascript; charset=utf-8", http.StatusOK},
		{"/assets/missing.js", "text/plain; charset=utf-8", http.StatusNotFound},
		{"/api", "application/problem+json", http.StatusNotFound},
		{"/api/v1/nope", "application/problem+json", http.StatusNotFound},
		{"/ws/room/abc", "application/problem+json", http.StatusNotFound},
	} {
		rec := get(t, h, tc.path)
		if rec.Code != tc.wantCode || rec.Header().Get("Content-Type") != tc.wantType {
			t.Errorf("GET %s = %d %q, want %d %q", tc.path, rec.Code, rec.Header().Get("Content-Type"), tc.wantCode, tc.wantType)
		}
	}
	if cc := get(t, h, "/assets/app-1.js").Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("assets Cache-Control = %q", cc)
	}
}

func TestNoWeb(t *testing.T) {
	if rec := get(t, New(Options{}), "/"); rec.Code != http.StatusNotFound {
		t.Errorf("GET / without a web build = %d, want 404", rec.Code)
	}
}

// The Go and TypeScript sides of the contract must agree on the protocol version. The source
// is read straight from the workspace, so this runs only inside the monorepo.
func TestProtocolVersionMatchesTypeScript(t *testing.T) {
	src, err := os.ReadFile("../../packages/protocol/src/index.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export const PROTOCOL_VERSION = (\d+);`).FindSubmatch(src)
	if m == nil {
		t.Fatal("PROTOCOL_VERSION not found in packages/protocol/src/index.ts")
	}
	if ts, _ := strconv.Atoi(string(m[1])); ts != ProtocolVersion {
		t.Errorf("api.ProtocolVersion = %d, @encore/protocol PROTOCOL_VERSION = %d", ProtocolVersion, ts)
	}
}
