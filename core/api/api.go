package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/catalog"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// ProtocolVersion is the wire contract version; it must equal PROTOCOL_VERSION in
// packages/protocol (a test checks it).
const ProtocolVersion = 1

// Options configures the handler returned by New.
type Options struct {
	// Version is reported as serverVersion by GET /api/v1/system/info.
	Version string
	// Web is the static web app build (apps/web/dist/client); nil serves no UI.
	Web fs.FS
	// Songs is the library index (core/index); nil serves an empty library.
	Songs *sql.DB
	// Online searches and fetches online audio; nil, or no yt-dlp on PATH, turns it off.
	Online *sources.YtDlp
	// Lyrics finds synced lyrics for songs without an .lrc file; nil turns lookups off.
	Lyrics *lyrics.LRCLIB
	// CacheDir keeps the audio taken out of video songs; "" plays them without sound.
	CacheDir string
	// Library returns the music folder, which Save Offline (POST /downloads) saves songs into;
	// nil, or "", turns saving off.
	Library func() string
	// AI runs ai_upgrade jobs with the AI worker (core/ai); nil turns upgrades off.
	AI *ai.Runner
	// Catalog is the song catalog (core/catalog); nil serves an empty one.
	Catalog *catalog.Catalog
	// TrustedOrigins are origins besides this server's own whose pages may change things here
	// and open the room socket (scheme://host, as http.CrossOriginProtection takes them): the
	// desktop app's own pages.
	TrustedOrigins []string
}

// SystemInfo is the body of GET /api/v1/system/info (openapi.yaml#/components/schemas/SystemInfo).
type SystemInfo struct {
	ProtocolVersion int          `json:"protocolVersion"`
	ServerVersion   string       `json:"serverVersion"`
	Capabilities    Capabilities `json:"capabilities"`
	AIWorker        *ai.Status   `json:"aiWorker,omitempty"`
	YtDlpVersion    string       `json:"ytDlpVersion,omitempty"`
	MusicFolder     bool         `json:"musicFolder"`
}

// Capabilities reports which optional features this server offers.
type Capabilities struct {
	YtDlpAvailable        bool `json:"ytDlpAvailable"`
	AIWorkerOnline        bool `json:"aiWorkerOnline"`
	LrclibMirrorReady     bool `json:"lrclibMirrorReady"`
	HostPinEnabled        bool `json:"hostPinEnabled"`
	GuestDownloadsAllowed bool `json:"guestDownloadsAllowed"`
}

// New returns the handler for /api/v1, /ws and, when opts.Web is set, the web app.
func New(opts Options) http.Handler {
	mux := http.NewServeMux()
	hub := newHub(opts)
	mux.HandleFunc("GET /api/v1/system/info", func(w http.ResponseWriter, r *http.Request) {
		info := systemInfo(r.Context(), opts, opts.AI.Status())
		info.Capabilities.HostPinEnabled = hub.PINEnabled()
		info.Capabilities.GuestDownloadsAllowed = !hub.PINEnabled() || hub.GuestDownloads()
		writeJSON(w, http.StatusOK, "application/json", info)
	})
	songRoutes(mux, opts)
	downloadRoutes(mux, opts)
	jobRoutes(mux, opts)
	catalogRoutes(mux, opts)
	fixRoutes(mux, opts)
	roomRoutes(mux, hub)
	if opts.Web != nil {
		mux.Handle("/", SPA(opts.Web))
	} else {
		mux.HandleFunc("/", notFound)
	}
	return guard(opts, hub, mux)
}

// systemInfo reports what this server can do now, with worker as the AI worker's status.
func systemInfo(ctx context.Context, opts Options, worker ai.Status) SystemInfo {
	info := SystemInfo{
		ProtocolVersion: ProtocolVersion,
		ServerVersion:   opts.Version,
		Capabilities:    Capabilities{YtDlpAvailable: opts.Online.Available(), AIWorkerOnline: worker.State == ai.StateReady},
		AIWorker:        &worker,
	}
	if info.Capabilities.YtDlpAvailable {
		info.YtDlpVersion = opts.Online.Version(ctx)
	}
	if opts.Library != nil && opts.Songs != nil { // saving needs both, as in POST /downloads
		dir := opts.Library()
		info.MusicFolder = dir != "" && library.Reachable(ctx, opts.Songs, dir) // Reachable("") checks the working directory
	}
	return info
}

// notFound answers with an RFC 9457 problem, as every /api error does.
func notFound(w http.ResponseWriter, _ *http.Request) {
	problem(w, http.StatusNotFound, "")
}

func problem(w http.ResponseWriter, status int, detail string) {
	body := map[string]any{"title": http.StatusText(status), "status": status}
	if detail != "" {
		body["detail"] = detail
	}
	writeJSON(w, status, "application/problem+json", body)
}

func writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
