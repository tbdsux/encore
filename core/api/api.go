package api

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"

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
	// Online searches and fetches online audio; nil turns online search off.
	Online *sources.YtDlp
	// Lyrics finds synced lyrics for songs without an .lrc file; nil turns lookups off.
	Lyrics *lyrics.LRCLIB
	// CacheDir keeps the audio taken out of video songs; "" plays them without sound.
	CacheDir string
}

// SystemInfo is the body of GET /api/v1/system/info (openapi.yaml#/components/schemas/SystemInfo).
type SystemInfo struct {
	ProtocolVersion int          `json:"protocolVersion"`
	ServerVersion   string       `json:"serverVersion"`
	Capabilities    Capabilities `json:"capabilities"`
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
	mux.HandleFunc("GET /api/v1/system/info", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, "application/json", SystemInfo{
			ProtocolVersion: ProtocolVersion,
			ServerVersion:   opts.Version,
			Capabilities:    Capabilities{YtDlpAvailable: opts.Online != nil},
		})
	})
	songRoutes(mux, opts)
	if opts.Web != nil {
		mux.Handle("/", SPA(opts.Web))
	} else {
		mux.HandleFunc("/", notFound)
	}
	return mux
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
