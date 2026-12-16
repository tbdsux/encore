// Command encore-desktop is the Encore desktop hub: the shared web app in the system webview,
// with the core API beside it (plan §8.4).
package main

import (
	"context"
	"database/sql"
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
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/api"
	"github.com/encore-karaoke/encore/core/catalog"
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

// whileJobs calls hold when jobs of the given types become active (queued, waiting or running)
// and the release it returned once none is left, then idle on every check that finds none,
// checking every interval until ctx is done.
func whileJobs(ctx context.Context, db *sql.DB, every time.Duration, types []string, hold func() (release func()), idle func()) {
	var release func()
	for {
		active, err := index.HasActiveJobs(ctx, db, types...)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				slog.Warn("job check", "err", err)
			}
		case active:
			if release == nil {
				release = hold()
			}
		default:
			if release != nil {
				release()
				release = nil
			}
			idle() // also after jobs that came and went between two checks
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// askToQuit asks before quitting while jobs of the given types are active, which would stop them
// until the next launch. Its listeners run on the main thread.
func askToQuit(db *sql.DB, types []string) {
	var asking, confirmed atomic.Bool
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if confirmed.Load() || e.SessionEnding { // the OS ends the session: no dialog then
			return
		}
		if asking.Load() {
			e.PreventDefault()
			return
		}
		if active, err := index.HasActiveJobs(context.Background(), db, types...); err != nil || !active {
			return
		}
		e.PreventDefault()
		asking.Store(true)
		go func() {
			defer asking.Store(false)
			r, err := mygo.Dialog.Message(mygo.MessageOptions{
				Type:    mygo.MessageWarning,
				Message: "Quit while Encore is getting and splitting songs?",
				Detail:  "The songs left in the queue continue the next time you open Encore.",
				Buttons: []string{"Quit", "Cancel"},
			})
			if err == nil && r.Button == 0 {
				confirmed.Store(true)
				mygo.App.Quit()
			}
		}()
	})
}

func main() {
	lib := &Library{}
	mygo.Bind(&Stage{}, lib)
	if os.Getenv("MYGO_GENERATE") != "" {
		// `mygo generate` runs the app only for Run to write the bindings: no folders, index or jobs.
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return // the running instance shows its window; two would run the same jobs
	}
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	// Opened from the Finder, the app has no terminal to log to, and launchd's PATH lacks the tools.
	if dir, err := mygo.App.Path(mygo.PathLogs); err != nil {
		slog.Warn("no log file", "err", err)
	} else if err := logTo(dir); err != nil {
		slog.Warn("no log file", "err", err)
	}
	if err := os.Setenv("PATH", sources.ToolDirs(os.Getenv("PATH"))); err != nil {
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
	lib.db, lib.settings = db, filepath.Join(dataDir, "settings.json")
	// Picks up changes since the last run, then keeps the library in step with the folder.
	go library.Watch(context.Background(), db, lib.Folder, library.RescanEvery, &lib.mu)
	online := sources.NewYtDlp(filepath.Join(dataDir, "online"))
	// Drop cached downloads and video audio unused for 30 days.
	go sources.Sweep(filepath.Join(dataDir, "online"), 30*24*time.Hour)
	go sources.Sweep(filepath.Join(dataDir, "audio"), 30*24*time.Hour)
	version := mygo.App.Version()
	lrclib := lyrics.NewLRCLIB(version)
	var runner *ai.Runner
	if command := ai.FindWorker(os.Getenv, dataDir); command != nil {
		runner = ai.NewRunner(db, command)
		slog.Info("ai worker", "command", command)
	} else {
		slog.Info("ai upgrades off: run `bun run worker:install`")
	}
	songCatalog := catalog.New(db, online, lrclib, lib.Folder, runner)
	if err := songCatalog.Load(context.Background()); err != nil {
		slog.Error("catalog load", "err", err)
	}
	if err := index.RequeueRunning(context.Background(), db); err != nil { // jobs a crash left running
		slog.Error("requeue jobs", "err", err)
	}
	jobsCtx, stopJobs := context.WithCancel(context.Background())
	var jobs sync.WaitGroup
	// The job types something runs: without a runner, upgrades wait for a run that has one.
	types := []string{index.JobDownload}
	jobs.Go(func() { songCatalog.Run(jobsCtx) })
	if runner != nil {
		types = append(types, index.JobUpgrade)
		jobs.Go(func() { runner.Run(jobsCtx) })
	}

	// Built apps load their pages from mygo://localhost/, so this scheme serves the web build and
	// /api together, as the self-hosted server does over HTTP: the web app's relative /api/v1
	// calls work unchanged. Under `mygo dev` pages come from devUrl instead, whose Vite proxy
	// sends /api to a server on :8080.
	handler := api.New(api.Options{
		Version: version, Web: web, Songs: db, Online: online, Lyrics: lrclib,
		CacheDir: filepath.Join(dataDir, "audio"), Library: lib.Folder,
		AI: runner, Catalog: songCatalog,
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
	// Closing the last window quits, unless jobs are active: then Encore finishes them first.
	mygo.App.OnWindowAllClosed(func() {
		if active, err := index.HasActiveJobs(context.Background(), db, types...); err != nil || !active {
			mygo.App.Quit()
		}
	})
	if !mygo.IsDev() { // `mygo dev` quits the app to reload it, and kills it 3 s later: no dialog there
		askToQuit(db, types)
	}
	mygo.App.WhenReady(func() {
		showWindow()
		jobs.Go(func() {
			whileJobs(jobsCtx, db, 30*time.Second, types, func() func() {
				return mygo.Power.KeepAwake("Getting and splitting songs", false)
			}, func() {
				if len(mygo.Windows()) == 0 { // the window was closed while jobs ran
					mygo.App.Quit()
				}
			})
		})
	})
	err = mygo.App.Run()
	if lan != nil {
		_ = lan.Close() // no requests reach the index once it closes
	}
	stopJobs() // also stops a running AI worker, which would otherwise outlive the app
	jobs.Wait()
	_ = db.Close()
	if err != nil {
		log.Fatal(err)
	}
}
