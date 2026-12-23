package main

import (
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
)

func TestLogTo(t *testing.T) {
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	name := filepath.Join(dir, "encore.log")
	write := func(size int64) {
		t.Helper()
		f, err := os.Create(name) //nolint:gosec // a test file
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	for _, tc := range []struct {
		size, kept int64 // kept: how many of the old (zero) bytes stay before the new line
	}{
		{size: 10, kept: 10},
		{size: maxLogSize + 1, kept: 0},
	} {
		write(tc.size)
		if err := logTo(dir); err != nil {
			t.Fatal(err)
		}
		slog.Info("hello from the test")
		b, err := os.ReadFile(name) //nolint:gosec // a test file
		if err != nil {
			t.Fatal(err)
		}
		added := int64(len(b)) - tc.kept
		if added <= 0 || added > 200 || strings.Trim(string(b[:tc.kept]), "\x00") != "" ||
			!strings.Contains(string(b[tc.kept:]), "hello from the test") {
			t.Errorf("log of %d bytes: %d bytes after a line; want %d old bytes, then the line", tc.size, len(b), tc.kept)
		}
	}
}

func TestMigrateFolder(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := index.Open(ctx, filepath.Join(dir, "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	music, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"musicFolder":"`+music+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	folders := library.NewFolders(db, nil)
	migrateFolder(ctx, folders, settings)
	if paths, err := folders.Paths(ctx); err != nil || len(paths) != 1 || paths[0] != music {
		t.Errorf("folders after the migration = %q, %v; want the old music folder", paths, err)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Errorf("settings.json is still there: %v", err)
	}
	migrateFolder(ctx, folders, settings) // nothing left to move: a no-op
	if paths, _ := folders.Paths(ctx); len(paths) != 1 {
		t.Errorf("a second start changed the folders: %q", paths)
	}
}

func TestScreenHoldsByWindow(t *testing.T) {
	var s Screen
	var released []string
	hold := func(name string) func() { return func() { released = append(released, name) } }
	set := func(window int, release func()) {
		if old := s.swap(window, release); old != nil {
			old()
		}
	}
	set(1, hold("main"))
	set(2, hold("stage"))
	set(1, nil) // the song is paused: the Stage still holds the display
	set(1, nil)
	if len(released) != 1 || released[0] != "main" {
		t.Errorf("released %q, want the main window's hold once", released)
	}
}

func TestServeLAN(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "encore") })
	first, err := serveLAN(handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	// A second one finds its port taken (by the first, or by anything else on 8080) and takes another.
	second, err := serveLAN(handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if first.Addr == second.Addr {
		t.Fatalf("both on %s", first.Addr)
	}
	for _, srv := range []*http.Server{first, second} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+srv.Addr+"/", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if string(b) != "encore" {
			t.Errorf("%s answered %q", srv.Addr, b)
		}
	}
}
