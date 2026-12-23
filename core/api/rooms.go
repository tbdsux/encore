package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/party"
)

// newHub is the party room's hub; the library index keeps its host PIN, when there is one.
func newHub(opts Options) *party.Hub {
	var store party.Store
	if opts.Songs != nil {
		store = indexStore{opts.Songs}
	}
	return party.NewHub(func(ctx context.Context, id string) (string, string, error) {
		if opts.Songs == nil {
			return "", "", errors.New("no music library")
		}
		s, err := index.GetSong(ctx, opts.Songs, id)
		if err != nil {
			return "", "", err
		}
		if off, err := onUnpluggedDrive(ctx, opts, s.Path); err != nil || off {
			return "", "", cmp.Or(err, errors.New("the song's drive is not connected"))
		}
		var m struct{ Title, Artist string }
		err = json.Unmarshal(s.Manifest, &m)
		return m.Title, m.Artist, err
	}, store)
}

// indexStore keeps the hub's host PIN in the library index's settings.
type indexStore struct{ db *sql.DB }

func (s indexStore) Setting(ctx context.Context, key string) (string, error) {
	return index.Setting(ctx, s.db, key)
}

func (s indexStore) SetSetting(ctx context.Context, key, value string) error {
	return index.SetSetting(ctx, s.db, key, value)
}

// roomRoutes serves the party room: the host PIN, starting or rejoining the room as the host,
// finding it, joining it as a guest, its settings, and its WebSocket.
func roomRoutes(mux *http.ServeMux, hub *party.Hub) {
	mux.HandleFunc("POST /api/v1/auth/host-pin", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Pin string `json:"pin"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			problem(w, http.StatusBadRequest, `Send {"pin": <the host PIN's 4 digits>}.`)
			return
		}
		token, err := hub.HostToken(clientAddr(r), body.Pin, bearer(r))
		var locked *party.LockedOutError
		switch {
		case errors.As(err, &locked):
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(locked.RetryAfter.Seconds()))))
			wait := "a minute"
			if mins := int(math.Ceil(locked.RetryAfter.Minutes())); mins > 1 {
				wait = fmt.Sprintf("%d minutes", mins)
			}
			problem(w, http.StatusTooManyRequests, "Too many wrong PINs: try again in "+wait+".")
		case errors.Is(err, party.ErrWrongPIN):
			problem(w, http.StatusForbidden, "That is not the host PIN.")
		case errors.Is(err, party.ErrInvalid):
			problem(w, http.StatusBadRequest, "The host PIN is 4 digits.")
		case err != nil:
			serverError(w, err)
		default:
			writeJSON(w, http.StatusOK, "application/json", token)
		}
	})

	mux.HandleFunc("POST /api/v1/rooms", func(w http.ResponseWriter, r *http.Request) {
		var body struct { // HostRequest: all optional
			party.Profile
			GuestToken string `json:"guestToken"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			problem(w, http.StatusBadRequest, "The body must be a JSON object with nickname and avatar.")
			return
		}
		var p *party.Profile // a phone becoming host names itself; the Controller sends none
		if body.Nickname != "" || body.Avatar != (party.Avatar{}) {
			p = &body.Profile
		}
		s, created, err := hub.Host(bearer(r), p, body.GuestToken)
		if errors.Is(err, party.ErrForbidden) {
			problem(w, http.StatusForbidden, "The host PIN is on: enter it to host.")
			return
		}
		if roomError(w, err) {
			return
		}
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
		s, err := hub.UpdateSettings(r.Context(), r.PathValue("roomId"), bearer(r), u)
		if errors.Is(err, party.ErrInvalid) {
			problem(w, http.StatusBadRequest, "A host PIN is 4 digits, and a theme one of the Stage's.")
			return
		}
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

// clientAddr names the asker for the host PIN's guess limit: its IP address.
// shortcut: behind a proxy (the web dev server) every client is the proxy, so they share one limit;
// take X-Forwarded-For from a configured proxy if Encore is ever served behind one.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
// shortcut: the first private address; a VPN or container bridge listed before Wi-Fi wins;
// advertise the hub by name with mDNS (plan §2) if that bites.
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
