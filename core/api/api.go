package api

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"os/exec"

	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
)

// ProtocolVersion is the wire contract version; it must equal PROTOCOL_VERSION in
// packages/protocol (a test checks it).
const ProtocolVersion = 2

// Options configures the handler returned by New.
type Options struct {
	// Version is reported as serverVersion by GET /api/v1/system/info.
	Version string
	// Web is the static web app build (apps/web/dist/client); nil serves no UI.
	Web fs.FS
	// Songs is the library index (core/index); nil serves an empty library.
	Songs *sql.DB
	// Lyrics finds synced lyrics for songs without an .lrc file; nil turns lookups off.
	Lyrics *lyrics.LRCLIB
	// CacheDir keeps the audio taken out of video songs and the covers of loose ones; "" plays
	// them without sound and shows no covers.
	CacheDir string
	// Folders are the music folders the library scans, managed under /api/v1/library/folders; nil
	// serves none.
	Folders *library.Folders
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
}

// Capabilities reports which optional features this server offers.
type Capabilities struct {
	LrclibMirrorReady bool `json:"lrclibMirrorReady"`
	HostPinEnabled    bool `json:"hostPinEnabled"`
	// FfmpegFound is whether the scan can read songs; looked up each time, so installing ffmpeg
	// shows without a restart.
	FfmpegFound bool `json:"ffmpegFound"`
}

// New returns the handler for /api/v1, /ws and, when opts.Web is set, the web app.
func New(opts Options) http.Handler {
	mux := http.NewServeMux()
	hub := newHub(opts)
	mux.HandleFunc("GET /api/v1/system/info", func(w http.ResponseWriter, _ *http.Request) {
		info := SystemInfo{ProtocolVersion: ProtocolVersion, ServerVersion: opts.Version}
		info.Capabilities.HostPinEnabled = hub.PINEnabled()
		_, err := exec.LookPath("ffprobe") // it comes with ffmpeg
		info.Capabilities.FfmpegFound = err == nil
		writeJSON(w, http.StatusOK, "application/json", info)
	})
	songRoutes(mux, opts)
	folderRoutes(mux, opts)
	fixRoutes(mux, opts)
	roomRoutes(mux, hub)
	if opts.Web != nil {
		mux.Handle("/", SPA(opts.Web))
	} else {
		mux.HandleFunc("/", notFound)
	}
	return guard(opts, hub, mux)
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
