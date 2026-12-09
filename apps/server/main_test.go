package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/index"
)

func TestRunServesAPIAndShutsDown(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	// A worker whose health check fails: the server must report it broken, with its sentence.
	worker := filepath.Join(t.TempDir(), "ai-separator")
	script := "#!/bin/sh\necho '{\"ok\": false, \"device\": \"cpu\", \"error\": \"Fake worker says no.\"}'\nexit 1\n"
	if err := os.WriteFile(worker, []byte(script), 0o700); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-addr", "127.0.0.1:0"}, func(key string) string {
			return map[string]string{"ENCORE_DATA_DIR": dataDir, "ENCORE_AI_WORKER": worker + " -"}[key]
		}, ready)
	}()

	var addr net.Addr
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatal(err)
	}

	get := func(path string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		return res.StatusCode, string(body)
	}
	// The old ENCORE_AI_WORKER form ends with "-"; the worker's check runs in the background.
	var status int
	var body string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if status, body = get("/api/v1/system/info"); !strings.Contains(body, `"state":"checking"`) {
			break
		}
	}
	if status != http.StatusOK || !strings.Contains(body, `"protocolVersion":1`) || !strings.Contains(body, `"aiWorkerOnline":false`) ||
		!strings.Contains(body, `"state":"broken"`) || !strings.Contains(body, `"error":"Fake worker says no."`) {
		t.Errorf("GET /api/v1/system/info = %d %s; want protocol 1 and the broken AI worker from ENCORE_AI_WORKER", status, body)
	}
	if status, body := get("/api/v1/catalog/packs"); status != http.StatusOK || !strings.Contains(body, `"id":"classics"`) {
		t.Errorf("GET /api/v1/catalog/packs = %d %s; want the loaded packs", status, body)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "encore.db")); err != nil {
		t.Errorf("index not created in the data dir from ENCORE_DATA_DIR: %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run after shutdown = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	if err := run(t.Context(), []string{"-nope"}, func(string) string { return "" }, nil); err == nil {
		t.Error("run accepted an unknown flag")
	}
}

func TestRunNeedsBothTLSFiles(t *testing.T) {
	err := run(t.Context(), []string{"-tls-cert", "cert.pem"}, func(string) string { return "" }, nil)
	if err == nil || !strings.Contains(err.Error(), "-tls-key") {
		t.Errorf("run with only -tls-cert = %v; want an error naming -tls-key", err)
	}
}

// A second server on the same data dir and address stops at the taken port, before it touches the
// first one's jobs.
func TestRunLeavesARunningServersJobs(t *testing.T) {
	dataDir := t.TempDir()
	db, err := index.Open(t.Context(), filepath.Join(dataDir, "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	job, err := index.AddJob(t.Context(), db, index.Job{Type: index.JobDownload, CatalogID: "c1"})
	if err == nil {
		_, _, err = index.NextJob(t.Context(), db, index.JobDownload) // the first server runs it
	}
	if err != nil {
		t.Fatal(err)
	}
	first, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if err := run(t.Context(), []string{"-addr", first.Addr().String(), "-data-dir", dataDir}, func(string) string { return "" }, nil); err == nil {
		t.Fatal("a second server ran on a taken port")
	}
	if j, _, err := index.LatestJob(t.Context(), db, index.JobDownload, "", "c1"); err != nil || j.ID != job.ID || j.Status != index.JobRunning {
		t.Errorf("first server's job = %+v, %v; want it still running", j, err)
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
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		whileJobs(ctx, db, 5*time.Millisecond, []string{index.JobDownload}, func() func() {
			events <- "hold"
			return func() { events <- "release" }
		})
	}()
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
	cancel()
	<-stopped
	if len(events) != 0 {
		t.Errorf("%d more events after the jobs ended", len(events))
	}
}
