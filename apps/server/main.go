// Command encore-server is the self-hosted Encore hub: the core API and the web app, embedded,
// in one binary.
package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/api"
	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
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
	// A server started by launchd or systemd has a bare PATH, without ffmpeg, yt-dlp or the worker.
	err := os.Setenv("PATH", sources.ToolDirs(os.Getenv("PATH")))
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
	libraryDir := flags.String("library-dir", getenv("ENCORE_LIBRARY_DIR"), "music folder to scan at startup (env ENCORE_LIBRARY_DIR)")
	aiWorker := flags.String("ai-worker", getenv("ENCORE_AI_WORKER"), "AI worker program that splits songs into stems; default <data-dir>/ai-worker/bin/ai-separator, else where `bun run worker:install` puts it, else ai-separator on PATH (env ENCORE_AI_WORKER)")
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
	// Bound first, the port keeps a second server from requeueing this one's running jobs or
	// claiming its queued ones before it finds the port taken.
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

	if *libraryDir != "" {
		watchCtx, stopWatching := context.WithCancel(ctx)
		watching := make(chan struct{})
		defer func() { stopWatching(); <-watching }() // stop scanning before closing the index
		go func() {
			defer close(watching)
			library.Watch(watchCtx, db, func() string { return *libraryDir }, library.RescanEvery, new(sync.Mutex))
		}()
	} else {
		slog.Info("no music folder: set -library-dir or ENCORE_LIBRARY_DIR to play local songs")
	}
	online := sources.NewYtDlp(filepath.Join(*dataDir, "online"))
	// Drop cached downloads and video audio unused for 30 days.
	go sources.Sweep(filepath.Join(*dataDir, "online"), 30*24*time.Hour)
	go sources.Sweep(filepath.Join(*dataDir, "audio"), 30*24*time.Hour)
	lrclib := lyrics.NewLRCLIB(version)
	var runner *ai.Runner
	// -ai-worker overrides ENCORE_AI_WORKER, its default.
	if command := ai.FindWorker(func(string) string { return *aiWorker }, *dataDir); command != nil {
		runner = ai.NewRunner(db, command)
		slog.Info("ai worker", "command", command)
	} else {
		workerDir := filepath.Join(*dataDir, "ai-worker")
		if abs, err := filepath.Abs(workerDir); err == nil { // bun runs the script from the repo root
			workerDir = abs
		}
		slog.Info("ai upgrades off: in the repo, run `bun run worker:install` (or `bun run worker:install \"" + workerDir + "\"`), or set -ai-worker or ENCORE_AI_WORKER")
	}
	songCatalog := catalog.New(db, online, lrclib, func() string { return *libraryDir }, runner)
	if err := songCatalog.Load(ctx); err != nil {
		slog.Error("catalog load", "err", err)
	}
	if err := index.RequeueRunning(ctx, db); err != nil { // jobs a crash left running
		slog.Error("requeue jobs", "err", err)
	}
	jobsCtx, stopJobs := context.WithCancel(ctx)
	var jobs sync.WaitGroup
	defer func() { stopJobs(); jobs.Wait() }() // stop the job loops before closing the index
	// The job types something runs: without a runner, upgrades wait for a run that has one.
	types := []string{index.JobDownload}
	jobs.Go(func() { songCatalog.Run(jobsCtx) })
	if runner != nil {
		types = append(types, index.JobUpgrade)
		jobs.Go(func() { runner.Run(jobsCtx) })
	}
	if runtime.GOOS == "darwin" { // a pack runs for hours: keep the Mac from sleeping meanwhile
		jobs.Go(func() { whileJobs(jobsCtx, db, 30*time.Second, types, func() func() { return caffeinate(jobsCtx) }) })
	}

	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(web, "index.html"); err != nil {
		slog.Warn("no web app embedded: run `bun run build` before building the server")
	}

	srv := &http.Server{
		Handler: api.New(api.Options{
			Version: version, Web: web, Songs: db, Online: online, Lyrics: lrclib,
			CacheDir: filepath.Join(*dataDir, "audio"), Library: func() string { return *libraryDir },
			AI: runner, Catalog: songCatalog,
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

// whileJobs calls hold when jobs of the given types become active (queued, waiting or running)
// and the release it returned once none is left, checking every interval until ctx is done.
func whileJobs(ctx context.Context, db *sql.DB, every time.Duration, types []string, hold func() (release func())) {
	var release func()
	for {
		active, err := index.HasActiveJobs(ctx, db, types...)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				slog.Warn("job check", "err", err)
			}
		case active && release == nil:
			release = hold()
		case !active && release != nil:
			release()
			release = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// caffeinate keeps macOS awake until the returned release is called, ctx is done or this
// process exits (-w).
func caffeinate(ctx context.Context) (release func()) {
	cmd := exec.CommandContext(ctx, "caffeinate", "-i", "-w", strconv.Itoa(os.Getpid())) //nolint:gosec // a fixed command; the argument is our pid
	if err := cmd.Start(); err != nil {
		slog.Warn("caffeinate: the Mac may sleep during jobs", "err", err)
		return func() {}
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	return func() { _ = cmd.Process.Kill(); <-done }
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}
