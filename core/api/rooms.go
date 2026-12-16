package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/party"
)

// roomRoutes serves the party room: starting or rejoining it as the host, finding it, joining it
// as a guest, its settings, and its WebSocket.
func roomRoutes(mux *http.ServeMux, opts Options) {
	hub := party.NewHub(func(ctx context.Context, id string) (string, string, error) {
		if opts.Songs == nil {
			return "", "", errors.New("no music library")
		}
		s, err := index.GetSong(ctx, opts.Songs, id)
		if err != nil {
			return "", "", err
		}
		var m struct{ Title, Artist string }
		err = json.Unmarshal(s.Manifest, &m)
		return m.Title, m.Artist, err
	})

	mux.HandleFunc("POST /api/v1/rooms", func(w http.ResponseWriter, r *http.Request) {
		s, created := hub.Host()
		s.Room.JoinURL = joinURL(r, s.Room.Code)
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, "application/json", s)
	})

	mux.HandleFunc("GET /api/v1/rooms/active", func(w http.ResponseWriter, r *http.Request) {
		room, ok := hub.Active()
		if !ok {
			problem(w, http.StatusNotFound, "No party yet: the host starts one by opening Encore.")
			return
		}
		room.JoinURL = joinURL(r, room.Code)
		writeJSON(w, http.StatusOK, "application/json", room)
	})

	mux.HandleFunc("POST /api/v1/rooms/{roomId}/join", func(w http.ResponseWriter, r *http.Request) {
		var p party.Profile
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&p); err != nil {
			problem(w, http.StatusBadRequest, "The body must be a JSON object with nickname and avatar.")
			return
		}
		s, err := hub.Join(r.PathValue("roomId"), p)
		if roomError(w, err) {
			return
		}
		s.Room.JoinURL = joinURL(r, s.Room.Code)
		writeJSON(w, http.StatusOK, "application/json", s)
	})

	mux.HandleFunc("PATCH /api/v1/rooms/{roomId}/settings", func(w http.ResponseWriter, r *http.Request) {
		var u party.SettingsUpdate
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&u); err != nil {
			problem(w, http.StatusBadRequest, "The body must be a JSON object of settings.")
			return
		}
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		s, err := hub.UpdateSettings(r.PathValue("roomId"), token, u)
		if !roomError(w, err) {
			writeJSON(w, http.StatusOK, "application/json", s)
		}
	})

	mux.HandleFunc("GET /ws/room/{roomId}", func(w http.ResponseWriter, r *http.Request) {
		if !hub.ServeWS(w, r, r.PathValue("roomId")) {
			problem(w, http.StatusNotFound, "No such room: it ended, or the server restarted.")
		}
	})
}

// roomError writes the problem for a Hub error; false for none.
func roomError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, party.ErrNoRoom):
		problem(w, http.StatusNotFound, "No such room: it ended, or the server restarted.")
	case errors.Is(err, party.ErrForbidden):
		problem(w, http.StatusForbidden, "Only the host can change the room's settings.")
	case errors.Is(err, party.ErrInvalid):
		problem(w, http.StatusBadRequest, "Pick a name of 1 to 32 characters and an avatar.")
	default:
		serverError(w, err)
	}
	return true
}

// joinURL is the Remote's address for the Stage's QR code: this request's address, but with this
// machine's LAN address for a loopback host (the Controller at localhost), which phones can't use.
func joinURL(r *http.Request, code string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	name, port, err := net.SplitHostPort(host)
	if err != nil {
		name, port = host, ""
	}
	if ip := net.ParseIP(name); name == "localhost" || ip != nil && ip.IsLoopback() {
		if lan := lanIP(); lan != "" {
			host = lan
			if port != "" {
				host = net.JoinHostPort(lan, port)
			}
		}
	}
	u := url.URL{Scheme: scheme, Host: host, Path: "/remote", RawQuery: url.Values{"room": {code}}.Encode()}
	return u.String()
}

// lanIP is this machine's private IPv4 address on the LAN, or "" when it has none.
// shortcut: the first private address; a VPN or container bridge listed before Wi-Fi wins. mDNS
// (plan §2) names the hub instead.
func lanIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP.String()
		}
	}
	return ""
}
