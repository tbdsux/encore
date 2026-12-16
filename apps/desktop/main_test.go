package main

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/index"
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

func TestLibraryFolder(t *testing.T) {
	l := &Library{settings: filepath.Join(t.TempDir(), "settings.json")}
	if got := l.Folder(); got != "" {
		t.Errorf("Folder before a choice = %q", got)
	}
	if err := os.WriteFile(l.settings, []byte(`{"musicFolder":"/Music"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := l.Folder(); got != "/Music" {
		t.Errorf("Folder = %q", got)
	}
}

func TestWhileJobs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	db, err := index.Open(ctx, filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	events := make(chan string, 10)
	idle := make(chan struct{}, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		whileJobs(ctx, db, 5*time.Millisecond, []string{index.JobDownload}, func() func() {
			events <- "hold"
			return func() { events <- "release" }
		}, func() {
			select {
			case idle <- struct{}{}:
			default:
			}
		})
	}()
	waitIdle := func() {
		t.Helper()
		select {
		case <-idle:
		case <-time.After(5 * time.Second):
			t.Fatal("no idle check")
		}
	}
	// A check that finds no job is idle even when none was held: jobs may come and go between two.
	waitIdle()
	next := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s", want)
		}
	}
	job, err := index.AddJob(ctx, db, index.Job{Type: index.JobDownload, CatalogID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	next("hold")
	time.Sleep(50 * time.Millisecond) // more checks while active hold nothing more
	if err := index.FinishJob(ctx, db, job.ID, index.JobDone, "", ""); err != nil {
		t.Fatal(err)
	}
	next("release")
	<-idle // one may be left from before the hold
	waitIdle()
	cancel()
	<-stopped
	if len(events) != 0 {
		t.Errorf("%d more events after the jobs ended", len(events))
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
