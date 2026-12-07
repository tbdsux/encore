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
		done <- run(ctx, []string{"-addr", "127.0.0.1:0"}, func(key string) string {
			return map[string]string{"ENCORE_DATA_DIR": dataDir}[key]
		}, ready)
	}()

	var addr net.Addr
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String()+"/api/v1/system/info", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"protocolVersion":1`) {
		t.Errorf("GET /api/v1/system/info = %d %s", res.StatusCode, body)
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
