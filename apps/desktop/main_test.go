package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWithToolDirs(t *testing.T) {
	sep := string(filepath.ListSeparator)
	if got := withToolDirs("/usr/bin" + sep + "/opt/homebrew/bin"); got != "/usr/bin"+sep+"/opt/homebrew/bin"+sep+"/usr/local/bin" {
		t.Errorf("withToolDirs = %q", got)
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
