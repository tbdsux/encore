// Command encore-desktop is the Encore desktop hub: the shared web app in the system webview,
// with the core API beside it (plan §8.4).
package main

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/encore-karaoke/encore/core/api"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// The web build, copied here by `bun run build` (package.json "embed-web"). Only .gitkeep is
// committed, so the module compiles before the web app is built.
//
//go:embed all:web
var webFiles embed.FS

// Stage shows the Stage display in a window of its own, for a TV or projector on a second
// screen. It backs PlatformAdapter.openStage in apps/web.
type Stage struct {
	mu  sync.Mutex
	win *mygo.Window
}

// Open shows the Stage window, creating it if it is not open yet.
func (s *Stage) Open() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.win == nil || s.win.IsDestroyed() {
		s.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Encore Stage",
			URL:             "/stage",
			Width:           1280,
			Height:          720,
			BackgroundColor: "#000000", // the Stage theme's surface-base
			StateKey:        "stage",
		})
		return
	}
	s.win.Show()
	s.win.Focus()
}

// Library is the music folder the user picked, scanned into the index. It backs
// PlatformAdapter.chooseMusicFolder in apps/web.
type Library struct {
	db       *sql.DB
	settings string     // settings.json in the app's user data folder
	mu       sync.Mutex // one scan at a time: a scan drops the songs outside its folder
}

type settings struct {
	MusicFolder string `json:"musicFolder"`
}

// Folder returns the music folder, or "" before one is chosen.
func (l *Library) Folder() string {
	b, err := os.ReadFile(l.settings)
	if err != nil {
		return ""
	}
	var s settings
	_ = json.Unmarshal(b, &s) // a damaged file means no folder: the user picks again
	return s.MusicFolder
}

// ChooseFolder asks for the music folder, keeps it and scans it, answering once the scan is done
// so the library can refresh; "" when the user cancels.
func (l *Library) ChooseFolder(ctx context.Context) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "Choose your music folder",
		ButtonLabel: "Use Folder",
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	b, err := json.Marshal(settings{MusicFolder: paths[0]})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(l.settings, b, 0o600); err != nil {
		return "", err
	}
	// Finish the scan even if the page reloads meanwhile.
	return paths[0], l.scan(context.WithoutCancel(ctx), paths[0])
}

func (l *Library) scan(ctx context.Context, dir string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	start := time.Now()
	n, err := library.Scan(ctx, l.db, dir)
	if err != nil {
		slog.Error("library scan", "dir", dir, "err", err)
		return err
	}
	slog.Info("library scanned", "dir", dir, "newOrChanged", n, "took", time.Since(start).Round(time.Millisecond))
	return nil
}

// toolDirs are where package managers put ffmpeg and yt-dlp on macOS. An app opened from the
// Finder gets launchd's PATH, which has none of them.
var toolDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

func withToolDirs(path string) string {
	dirs := filepath.SplitList(path)
	for _, d := range toolDirs {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

func main() {
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Setenv("PATH", withToolDirs(os.Getenv("PATH"))); err != nil {
		log.Fatal(err)
	}
	dataDir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Fatal(err)
	}
	db, err := index.Open(context.Background(), filepath.Join(dataDir, "encore.db"))
	if err != nil {
		log.Fatal(err)
	}
	lib := &Library{db: db, settings: filepath.Join(dataDir, "settings.json")}
	if dir := lib.Folder(); dir != "" {
		go func() { _ = lib.scan(context.Background(), dir) }() // pick up changes since last run
	}
	online, err := sources.NewYtDlp(filepath.Join(dataDir, "online"))
	if err != nil {
		slog.Info("online search off", "reason", err)
	}

	// Built apps load their pages from mygo://localhost/, so this scheme serves the web build and
	// /api together, as the self-hosted server does over HTTP: the web app's relative /api/v1
	// calls work unchanged. Under `mygo dev` pages come from devUrl instead, whose Vite proxy
	// sends /api to a server on :8080.
	version := mygo.App.Version()
	handler := api.New(api.Options{
		Version: version, Web: web, Songs: db, Online: online, Lyrics: lyrics.NewLRCLIB(version),
		CacheDir: filepath.Join(dataDir, "audio"),
	})
	if err := mygo.Protocol.Handle("mygo", handler); err != nil {
		log.Fatal(err)
	}
	mygo.Bind(&Stage{}, lib)

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:           "Encore",
			URL:             "/",
			Width:           1280,
			Height:          800,
			MinWidth:        720,
			MinHeight:       480,
			BackgroundColor: "#130b14", // --encore-color-surface-base, until the page paints
			StateKey:        "main",
		})
	})
	err = mygo.App.Run()
	_ = db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
