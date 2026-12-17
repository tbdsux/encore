package library

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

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

func TestToolDirs(t *testing.T) {
	if got, want := ToolDirs("/usr/bin:/opt/homebrew/bin"), "/usr/bin:/opt/homebrew/bin:/usr/local/bin"; got != want {
		t.Errorf("ToolDirs = %q, want %q", got, want)
	}
}
