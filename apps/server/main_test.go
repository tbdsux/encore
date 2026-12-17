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
)

func TestRunServesAPIAndShutsDown(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		args := []string{"-addr", "127.0.0.1:0", "-library-dir", t.TempDir(), "-library-dir", t.TempDir()}
		done <- run(ctx, args, func(key string) string {
			return map[string]string{"ENCORE_DATA_DIR": dataDir, "ENCORE_LIBRARY_DIR": "/replaced/by/the/flags"}[key]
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
	if status, body := get("/api/v1/system/info"); status != http.StatusOK || !strings.Contains(body, `"protocolVersion":2`) {
		t.Errorf("GET /api/v1/system/info = %d %s; want protocol 2", status, body)
	}
	if status, body := get("/api/v1/library/folders"); status != http.StatusOK || strings.Count(body, `"pinned":true`) != 2 {
		t.Errorf("GET /api/v1/library/folders = %d %s; want both -library-dir folders, pinned", status, body)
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

// A second server on the same data dir and address stops at the taken port, before it opens the
// first one's index.
func TestRunStopsAtATakenPort(t *testing.T) {
	dataDir := t.TempDir()
	first, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if err := run(t.Context(), []string{"-addr", first.Addr().String(), "-data-dir", dataDir}, func(string) string { return "" }, nil); err == nil {
		t.Fatal("a second server ran on a taken port")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "encore.db")); err == nil {
		t.Error("the second server opened an index")
	}
}
