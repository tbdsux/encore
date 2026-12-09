package ai

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFindWorker(t *testing.T) {
	installed := t.TempDir()
	bin := filepath.Join(installed, "ai-worker", "bin", "ai-separator")
	notExecutable := t.TempDir()
	onPath := t.TempDir()
	for _, f := range []struct {
		path string
		mode os.FileMode
	}{
		{bin, 0o700},
		{filepath.Join(notExecutable, "ai-worker", "bin", "ai-separator"), 0o600},
		{filepath.Join(onPath, "ai-separator"), 0o700},
	} {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.path, []byte("#!/bin/sh\n"), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", t.TempDir()) // no default install, until the last check adds one
	for _, tc := range []struct {
		name, env, dataDir, path string
		want                     []string
	}{
		{"env", "uv run --project /w ai-separator", installed, onPath, []string{"uv", "run", "--project", "/w", "ai-separator"}},
		{"env with the old request argument", "/w/bin/ai-separator -", installed, onPath, []string{"/w/bin/ai-separator"}},
		{"installed", "", installed, onPath, []string{bin}},
		{"blank env", "  ", installed, "", []string{bin}},
		{"not executable", "", notExecutable, onPath, []string{filepath.Join(onPath, "ai-separator")}},
		{"on PATH", "", t.TempDir(), onPath, []string{filepath.Join(onPath, "ai-separator")}},
		{"none", "-", t.TempDir(), t.TempDir(), nil},
	} {
		t.Setenv("PATH", tc.path)
		getenv := func(k string) string {
			if k == "ENCORE_AI_WORKER" {
				return tc.env
			}
			return ""
		}
		if got := FindWorker(getenv, tc.dataDir); !slices.Equal(got, tc.want) {
			t.Errorf("%s: FindWorker = %q, want %q", tc.name, got, tc.want)
		}
	}

	// encore-server, with a dataDir of its own, finds `bun run worker:install`'s default folder.
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	def := filepath.Join(config, "Encore", "ai-worker", "bin", "ai-separator")
	if err := os.MkdirAll(filepath.Dir(def), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // a test stand-in for the AI worker
		t.Fatal(err)
	}
	t.Setenv("PATH", onPath)
	if got := FindWorker(func(string) string { return "" }, t.TempDir()); !slices.Equal(got, []string{def}) {
		t.Errorf("default install: FindWorker = %q, want %q", got, def)
	}
}
