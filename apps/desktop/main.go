// Command encore-desktop is the Encore desktop hub: the shared web app in the system webview,
// with the core API beside it (plan §8.4).
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/encore-karaoke/encore/core/api"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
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

// Screen keeps the display on for the windows that ask, as while a song plays. It backs
// PlatformAdapter.keepAwake in apps/web.
type Screen struct {
	mu    sync.Mutex
	holds map[int]func() // by window id: what lets the display sleep again
}

// KeepAwake keeps the display on for the calling window, until it calls with false or closes.
func (s *Screen) KeepAwake(ctx context.Context, on bool) {
	win := mygo.CallerWindow(ctx)
	if win == nil {
		return
	}
	var release func()
	if on {
		sleep := mygo.Power.KeepAwake("Playing karaoke", true) // sleep runs once, however often it's called
		off := win.OnClosed(sleep)
		release = func() { off(); sleep() }
	}
	if old := s.swap(win.ID(), release); old != nil {
		old()
	}
}

// swap keeps release for window id and returns the one it had. mygo's calls wait for the main
// thread, so none runs under the lock.
func (s *Screen) swap(id int, release func()) (old func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds == nil {
		s.holds = map[int]func(){}
	}
	old = s.holds[id]
	s.holds[id] = release
	return old
}

// Library picks music folders with the system's folder dialog. It backs
// PlatformAdapter.pickFolder in apps/web, which adds the folder through the API like any other.
type Library struct{}

// PickFolder asks for a music folder and returns its path, or "" when the user cancels.
func (Library) PickFolder(ctx context.Context) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      mygo.CallerWindow(ctx),
		Title:       "Add a music folder",
		ButtonLabel: "Add Folder",
		Directory:   true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// migrateFolder adds the one music folder older versions kept in settings (settings.json in the
// app's user data folder) to the library's folders, then deletes that file.
func migrateFolder(ctx context.Context, folders *library.Folders, settings string) {
	b, err := os.ReadFile(settings) //nolint:gosec // the app's own settings file
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var old struct {
		MusicFolder string `json:"musicFolder"`
	}
	if err == nil && json.Unmarshal(b, &old) == nil && old.MusicFolder != "" {
		if _, err := folders.Add(ctx, old.MusicFolder); err != nil {
			slog.Warn("the music folder from before could not be added; add it again", "folder", old.MusicFolder, "err", err)
		}
	}
	if err := os.Remove(settings); err != nil {
		slog.Warn("settings", "err", err)
	}
}

// serveLAN serves handler on port 8080 of every interface, or on any free port when that one is
// taken (encore-server running too); the server's Addr is localhost and that port.
func serveLAN(handler http.Handler) (*http.Server, error) {
	lc := new(net.ListenConfig)
	ln, err := lc.Listen(context.Background(), "tcp", ":8080")
	if err != nil {
		if ln, err = lc.Listen(context.Background(), "tcp", ":0"); err != nil {
			return nil, err
		}
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort("localhost", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("LAN server", "err", err)
		}
	}()
	return srv, nil
}

// maxLogSize is how large encore.log may grow before the next start empties it.
const maxLogSize = 5 << 20

// logTo sends log and slog (whose default handler writes through log) to stderr and to
// encore.log in dir, emptied first when over maxLogSize.
func logTo(dir string) error {
	name := filepath.Join(dir, "encore.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(name); err == nil && info.Size() > maxLogSize {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(name, flags, 0o600) //nolint:gosec // the app's own logs folder
	if err != nil {
		return err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return nil
}

func main() {
	mygo.Bind(&Stage{}, Library{}, &Screen{})
	if os.Getenv("MYGO_GENERATE") != "" {
		// `mygo generate` runs the app only for Run to write the bindings: no folders or index.
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return // the running instance shows its window; two would scan into the same index
	}
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	// Opened from the Finder, the app has no terminal to log to, and launchd's PATH lacks ffmpeg.
	if dir, err := mygo.App.Path(mygo.PathLogs); err != nil {
		slog.Warn("no log file", "err", err)
	} else if err := logTo(dir); err != nil {
		slog.Warn("no log file", "err", err)
	}
	if err := os.Setenv("PATH", library.ToolDirs(os.Getenv("PATH"))); err != nil {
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
	folders := library.NewFolders(db, nil)
	migrateFolder(context.Background(), folders, filepath.Join(dataDir, "settings.json"))
	// Picks up changes since the last run, then keeps the library in step with the folders.
	watchCtx, stopWatching := context.WithCancel(context.Background())
	var watching sync.WaitGroup
	watching.Go(func() { library.Watch(watchCtx, db, folders, library.RescanEvery) })
	// Drop the audio of video songs unplayed, and covers unseen, for 30 days.
	go library.Sweep(filepath.Join(dataDir, "audio"), 30*24*time.Hour)
	version := mygo.App.Version()
	lrclib := lyrics.NewLRCLIB(version)

	// Built apps load their pages from mygo://localhost/, so this scheme serves the web build and
	// /api together, as the self-hosted server does over HTTP: the web app's relative /api/v1
	// calls work unchanged. Under `mygo dev` pages come from devUrl instead, whose Vite proxy
	// sends /api to a server on :8080.
	handler := api.New(api.Options{
		Version: version, Web: web, Songs: db, Lyrics: lrclib,
		CacheDir: filepath.Join(dataDir, "audio"), Folders: folders,
		// This app's pages (mygo's origins on macOS and Linux, and on Windows) open the room
		// socket on the LAN server below, another origin than theirs.
		TrustedOrigins: []string{"mygo://localhost", "http://mygo.localhost"},
	})
	// Guests' phones reach the party room and the Remote over HTTP on the LAN, and this app's own
	// pages open the room's WebSocket there: the mygo scheme carries no WebSockets. Their requests
	// get its address as their host, so the room's join URL names it (core/api joinURL). Under
	// `mygo dev` the pages use the Vite proxy to a server on :8080 instead.
	pageHost := "localhost"
	var lan *http.Server
	if !mygo.IsDev() {
		if lan, err = serveLAN(handler); err != nil {
			slog.Warn("no LAN server: guests can't join the party", "err", err)
		} else {
			pageHost = lan.Addr
			slog.Info("party room on the LAN", "addr", lan.Addr)
		}
	}
	err = mygo.Protocol.Handle("mygo", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.Host = pageHost
		handler.ServeHTTP(w, r)
	}))
	if err != nil {
		log.Fatal(err)
	}

	var win *mygo.Window // main thread only
	showWindow := func() {
		if win != nil && !win.IsDestroyed() {
			win.Restore()
			win.Show()
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Encore",
			URL:             "/",
			Width:           1280,
			Height:          800,
			MinWidth:        720,
			MinHeight:       480,
			BackgroundColor: "#130b14", // --encore-color-surface-base, until the page paints
			StateKey:        "main",
		})
	}
	mygo.App.OnSecondInstance(func([]string, string) { showWindow() })
	mygo.App.OnActivate(func(visible bool) { // the Dock icon of an app whose windows are closed
		if !visible {
			showWindow()
		}
	})
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	mygo.App.WhenReady(showWindow)
	err = mygo.App.Run()
	if lan != nil {
		_ = lan.Close() // no requests reach the index once it closes
	}
	stopWatching()
	watching.Wait() // no scan writes to the index once it closes
	_ = db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
