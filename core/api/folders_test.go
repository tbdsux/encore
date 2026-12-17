package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := index.Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func postJSON(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body)))
	return rec
}

func TestFolderRoutes(t *testing.T) {
	ctx := t.Context()
	db := testDB(t)
	root, err := filepath.EvalSymlinks(t.TempDir()) // as the library keeps folders
	if err != nil {
		t.Fatal(err)
	}
	pinned, music, drive := filepath.Join(root, "pinned"), filepath.Join(root, "music"), filepath.Join(root, "drive")
	for _, d := range []string{pinned, music, drive} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	h := New(Options{Songs: db, Folders: library.NewFolders(db, []string{pinned})})
	list := func() []library.Folder {
		t.Helper()
		return decode[struct{ Folders []library.Folder }](t, get(t, h, "/api/v1/library/folders")).Folders
	}
	if got := list(); len(got) != 1 || got[0].Path != pinned || !got[0].Pinned {
		t.Fatalf("GET folders = %+v, want the pinned one", got)
	}

	rec := postJSON(t, h, "/api/v1/library/folders", `{"path":"`+music+`"}`)
	added := decode[library.Folder](t, rec)
	if rec.Code != http.StatusCreated || added.Path != music || added.ID == "" {
		t.Fatalf("POST folder = %d %s", rec.Code, rec.Body)
	}
	for body, want := range map[string]int{
		`{}`:                       http.StatusBadRequest,
		`{"path":"relative"}`:      http.StatusBadRequest,
		`{"path":"` + music + `"}`: http.StatusBadRequest, // already added
		`{"path":"` + filepath.Join(music, "x") + `"}`: http.StatusBadRequest,
		`{"path":"` + music + `","other":1}`:           http.StatusBadRequest,
	} {
		if rec := postJSON(t, h, "/api/v1/library/folders", body); rec.Code != want || !strings.Contains(rec.Header().Get("Content-Type"), "problem") {
			t.Errorf("POST %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := send(t, h, http.MethodDelete, "/api/v1/library/folders/"+list()[0].ID, ""); rec.Code != http.StatusConflict {
		t.Errorf("DELETE the pinned folder = %d, want 409", rec.Code)
	}
	if rec := send(t, h, http.MethodDelete, "/api/v1/library/folders/nope", ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE an unknown folder = %d, want 404", rec.Code)
	}
	if rec := send(t, h, http.MethodDelete, "/api/v1/library/folders/"+added.ID, ""); rec.Code != http.StatusNoContent || len(list()) != 1 {
		t.Errorf("DELETE the added folder = %d, %d folders left", rec.Code, len(list()))
	}

	// A drive unplugged: its songs are listed as offline, don't play and can't be queued.
	if rec := postJSON(t, h, "/api/v1/library/folders", `{"path":"`+drive+`"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST drive = %d %s", rec.Code, rec.Body)
	}
	const id = "01JF8Z5Q4N2V7XK3M9T6R8W0YD"
	if err := index.PutSong(ctx, db, index.Song{
		ID: id, Path: filepath.Join(drive, "Song.mp3"), Title: "Song", Artist: "Band",
		Manifest: []byte(`{"id":"` + id + `","title":"Song","artist":"Band","assets":{}}`),
	}); err != nil {
		t.Fatal(err)
	}
	found := decode[struct {
		Songs   []json.RawMessage
		Offline []string
	}](t, get(t, h, "/api/v1/songs/search?q=song"))
	if len(found.Songs) != 1 || len(found.Offline) != 1 || found.Offline[0] != id {
		t.Errorf("search = %+v, want the song listed as offline", found)
	}
	if rec := get(t, h, "/api/v1/songs/"+id+"/stream/base"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not connected") {
		t.Errorf("stream of an unplugged drive's song = %d %s, want 409", rec.Code, rec.Body)
	}
	host := decode[struct{ Room struct{ ID string } }](t, postJSON(t, h, "/api/v1/rooms", ""))
	if host.Room.ID == "" {
		t.Fatal("no room")
	}
	if drives := list(); len(drives) != 2 || drives[1].Connected || drives[1].Songs != 1 {
		t.Errorf("GET folders = %+v, want the drive disconnected with its song", drives)
	}

	// Browsing lists the machine's folders, not its files.
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	listing := decode[library.Listing](t, get(t, h, "/api/v1/library/browse?path="+root))
	if len(listing.Folders) != 3 || listing.Path != root {
		t.Errorf("browse = %+v, want its three folders", listing)
	}
	if rec := get(t, h, "/api/v1/library/browse?path=relative"); rec.Code != http.StatusBadRequest {
		t.Errorf("browse a relative path = %d, want 400", rec.Code)
	}
	if rec := get(t, New(Options{Songs: db}), "/api/v1/library/folders"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"folders":[]`) {
		t.Errorf("GET folders without a library = %d %s", rec.Code, rec.Body)
	}
}
