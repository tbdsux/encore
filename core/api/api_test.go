package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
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
	for _, key := range []string{"ytDlpAvailable", "aiWorkerOnline", "lrclibMirrorReady", "hostPinEnabled", "guestDownloadsAllowed"} {
		if caps[key] != false {
			t.Errorf("capabilities.%s = %v, want false", key, caps[key])
		}
	}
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
