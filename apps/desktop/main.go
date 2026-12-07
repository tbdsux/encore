// Command encore-desktop is the Encore desktop hub: the shared web app in the system webview,
// with the core API beside it (plan §8.4).
package main

import (
	"embed"
	"io/fs"
	"log"
	"sync"

	"github.com/egoist/mygo"

	"github.com/encore-karaoke/encore/core/api"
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

func main() {
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	// Built apps load their pages from mygo://localhost/, so this scheme serves the web build and
	// /api together, as the self-hosted server does over HTTP: the web app's relative /api/v1
	// calls work unchanged. Under `mygo dev` pages come from devUrl instead, whose Vite proxy
	// sends /api to a server on :8080.
	if err := mygo.Protocol.Handle("mygo", api.New(api.Options{Version: mygo.App.Version(), Web: web})); err != nil {
		log.Fatal(err)
	}
	mygo.Bind(&Stage{})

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
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
