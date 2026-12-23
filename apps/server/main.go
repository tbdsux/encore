// Command encore-server is the self-hosted Encore hub: the core API and the web app, embedded,
// in one binary.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/encore-karaoke/encore/core/api"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
)

// The web build, copied here by `bun run build` (see package.json "embed-web"). Only
// .gitkeep is committed, so the module compiles before the web app is built.
//
//go:embed all:web
var webFiles embed.FS

// version is set at link time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A server started by launchd or systemd has a bare PATH, without ffmpeg.
	err := os.Setenv("PATH", library.ToolDirs(os.Getenv("PATH")))
	if err == nil {
		err = run(ctx, os.Args[1:], os.Getenv, nil)
	}
	stop()
	if err != nil {
		slog.Error("encore-server", "err", err)
		os.Exit(1)
	}
}

// run serves until ctx is done, then shuts down gracefully. ready, when set, receives the
// listening address.
func run(ctx context.Context, args []string, getenv func(string) string, ready chan<- net.Addr) error {
	flags := flag.NewFlagSet("encore-server", flag.ContinueOnError)
	addr := flags.String("addr", envOr(getenv, "ENCORE_ADDR", ":8080"), "listen address (env ENCORE_ADDR)")
	dataDir := flags.String("data-dir", envOr(getenv, "ENCORE_DATA_DIR", "data"), "where the library database lives (env ENCORE_DATA_DIR)")
	// Music folders set here are pinned: the app lists them but cannot remove them. The flag
	// repeats; the environment variable holds a list (":" between paths, ";" on Windows).
	libraryDirs := filepath.SplitList(getenv("ENCORE_LIBRARY_DIR"))
	fromFlags := false
	flags.Func("library-dir", "music folder to scan, besides the ones added in the app; repeat for more (env ENCORE_LIBRARY_DIR, a path list)", func(dir string) error {
		if !fromFlags { // the flags replace the environment's list
			libraryDirs, fromFlags = nil, true
		}
		libraryDirs = append(libraryDirs, dir)
		return nil
	})
	tlsCert := flags.String("tls-cert", getenv("ENCORE_TLS_CERT"), "TLS certificate file, to serve HTTPS with -tls-key (env ENCORE_TLS_CERT)")
	tlsKey := flags.String("tls-key", getenv("ENCORE_TLS_KEY"), "TLS key file, to serve HTTPS with -tls-cert (env ENCORE_TLS_KEY)")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		return errors.New("HTTPS needs both -tls-cert and -tls-key")
	}

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	// Bound first, the port keeps a second server from scanning into this one's index before it
	// finds the port taken.
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }() // Serve closes it too; this covers returning before it
	db, err := index.Open(ctx, filepath.Join(*dataDir, "encore.db"))
	if err != nil {
		return fmt.Errorf("open index: %w", err)
	}
	defer func() { _ = db.Close() }()

	folders := library.NewFolders(db, libraryDirs)
	watchCtx, stopWatching := context.WithCancel(ctx)
	watching := make(chan struct{})
	defer func() { stopWatching(); <-watching }() // stop scanning before closing the index
	go func() {
		defer close(watching)
		library.Watch(watchCtx, db, folders, library.RescanEvery)
	}()
	if paths, err := folders.Paths(ctx); err == nil && len(paths) == 0 {
		slog.Info("no music folder yet: add one in the app, or start with -library-dir")
	}
	// Drop the audio of video songs unplayed, and covers unseen, for 30 days.
	go library.Sweep(filepath.Join(*dataDir, "audio"), 30*24*time.Hour)
	lrclib := lyrics.NewLRCLIB(version)

	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(web, "index.html"); err != nil {
		slog.Warn("no web app embedded: run `bun run build` before building the server")
	}

	srv := &http.Server{
		Handler: api.New(api.Options{
			Version: version, Web: web, Songs: db, Lyrics: lrclib,
			CacheDir: filepath.Join(*dataDir, "audio"), Folders: folders,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("encore-server listening", "addr", ln.Addr().String(), "https", *tlsCert != "", "version", version, "dataDir", *dataDir)
	if ready != nil {
		ready <- ln.Addr()
	}

	errc := make(chan error, 1)
	go func() {
		if *tlsCert != "" {
			errc <- srv.ServeTLS(ln, *tlsCert, *tlsKey)
		} else {
			errc <- srv.Serve(ln)
		}
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}
