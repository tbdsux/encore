package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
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
		})
	})
	if opts.Web != nil {
		mux.Handle("/", SPA(opts.Web))
	} else {
		mux.HandleFunc("/", notFound)
	}
	return mux
}

// notFound answers with an RFC 9457 problem, as every /api error does.
func notFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, "application/problem+json", map[string]any{
		"title":  http.StatusText(http.StatusNotFound),
		"status": http.StatusNotFound,
	})
}

func writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
