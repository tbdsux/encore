package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/encore-karaoke/encore/core/party"
)

// guard runs mux under the access rules of plan §13.2. Same site: a browser may change things,
// or open the room socket, only from this server's own pages (or opts.TrustedOrigins); requests
// with no Origin, from native apps and tools, pass. Host PIN: with it on, a request that changes
// the library or the server needs a host token (POST /auth/host-pin) as its bearer token.
func guard(opts Options, hub *party.Hub, mux *http.ServeMux) http.Handler {
	sameSite := http.NewCrossOriginProtection()
	for _, o := range opts.TrustedOrigins {
		if err := sameSite.AddTrustedOrigin(o); err != nil {
			panic(fmt.Sprintf("api: trusted origin %q: %v", o, err))
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check := r
		if strings.HasPrefix(r.URL.Path, "/ws/") {
			// A socket's handshake is a GET, which the rule lets through: check it as a change.
			check = r.Clone(r.Context())
			check.Method = http.MethodPost
		}
		if sameSite.Check(check) != nil {
			problem(w, http.StatusForbidden, "Encore takes changes only from its own pages.")
			return
		}
		if !hostAllowed(hub, mux, r) {
			problem(w, http.StatusForbidden, "The host PIN is on: only the host can do that.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// guestRoutes change things but are open to guests under the host PIN: each checks its caller.
var guestRoutes = map[string]bool{
	"POST /api/v1/auth/host-pin":            true,
	"POST /api/v1/rooms":                    true, // Host takes a host token
	"POST /api/v1/rooms/{roomId}/join":      true,
	"PATCH /api/v1/rooms/{roomId}/settings": true, // the room's host only
}

// hostAllowed reports whether r may go ahead under the host PIN. Save Offline is open to guests
// when the room allows guest downloads.
func hostAllowed(hub *party.Hub, mux *http.ServeMux, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if !hub.PINEnabled() || hub.ValidHostToken(bearer(r)) {
		return true
	}
	_, pattern := mux.Handler(r)
	return guestRoutes[pattern] || pattern == "POST /api/v1/downloads" && hub.GuestDownloads()
}

func bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}
