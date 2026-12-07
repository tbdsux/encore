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
	err := run(ctx, os.Args[1:], os.Getenv, nil)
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
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}

	if err := os.MkdirAll(*dataDir, 0o750); err != nil {
		return err
	}
	db, err := index.Open(ctx, filepath.Join(*dataDir, "encore.db"))
	if err != nil {
		return fmt.Errorf("open index: %w", err)
	}
	defer func() { _ = db.Close() }()

	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(web, "index.html"); err != nil {
		slog.Warn("no web app embedded: run `bun run build` before building the server")
	}

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           api.New(api.Options{Version: version, Web: web}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("encore-server listening", "addr", ln.Addr().String(), "version", version, "dataDir", *dataDir)
	if ready != nil {
		ready <- ln.Addr()
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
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
