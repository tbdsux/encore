package api

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/party"
)

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	return v
}

func TestRooms(t *testing.T) {
	db := testDB(t)
	if err := index.PutSong(t.Context(), db, index.Song{
		ID: "01JF8Z5Q4N2V7XK3M9T6R8W0YD", Path: "/Music/Song.mp3", Title: "Zib Zab", Artist: "Quorple",
		Manifest: []byte(`{"title":"Zib Zab","artist":"Quorple"}`),
	}); err != nil {
		t.Fatal(err)
	}
	h := New(Options{Songs: db})

	if rec := get(t, h, "/api/v1/rooms/active"); rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("active room before any = %d %s", rec.Code, rec.Body)
	}
	rec := postJSON(t, h, "/api/v1/rooms", "")
	host := decode[party.Session](t, rec)
	if rec.Code != http.StatusCreated || host.GuestToken == "" || len(host.Room.Code) != 4 || !host.Room.Settings.FairRotation {
		t.Fatalf("POST /rooms = %d %+v", rec.Code, host)
	}
	if u, err := url.Parse(host.Room.JoinURL); err != nil || u.Path != "/remote" || u.Query().Get("room") != host.Room.Code {
		t.Errorf("joinUrl = %q", host.Room.JoinURL)
	}
	rec = postJSON(t, h, "/api/v1/rooms", "")
	if again := decode[party.Session](t, rec); rec.Code != http.StatusOK || again.Room.ID != host.Room.ID || again.GuestToken == host.GuestToken {
		t.Errorf("POST /rooms again = %d %+v: want the room, a new host token", rec.Code, again)
	}
	if room := decode[party.Room](t, get(t, h, "/api/v1/rooms/active")); room.ID != host.Room.ID || room.JoinURL == "" {
		t.Errorf("active room = %+v", room)
	}

	join := "/api/v1/rooms/" + host.Room.ID + "/join"
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{join, `{"nickname":"Ada","avatar":{"emoji":"🦊","color":"#fa8746"}}`, http.StatusOK},
		{join, `{"nickname":"","avatar":{"emoji":"🦊","color":"#fa8746"}}`, http.StatusBadRequest},
		{join, `nope`, http.StatusBadRequest},
		{"/api/v1/rooms/old/join", `{"nickname":"Ada","avatar":{"emoji":"🦊","color":"#fa8746"}}`, http.StatusNotFound},
	} {
		if rec := postJSON(t, h, tc.path, tc.body); rec.Code != tc.code {
			t.Errorf("POST %s %s = %d %s, want %d", tc.path, tc.body, rec.Code, rec.Body, tc.code)
		}
	}
	ada := decode[party.Session](t, postJSON(t, h, join, `{"nickname":"Ada","avatar":{"emoji":"🦊","color":"#fa8746"}}`))

	settings := func(token, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/v1/rooms/"+host.Room.ID+"/settings", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := settings(ada.GuestToken, `{"fairRotation":false}`); rec.Code != http.StatusForbidden {
		t.Errorf("a guest's PATCH settings = %d", rec.Code)
	}
	if rec := settings(host.GuestToken, `{"fairRotation":false,"stageTheme":"classic"}`); rec.Code != http.StatusOK ||
		decode[party.Settings](t, rec) != (party.Settings{StageTheme: "classic"}) {
		t.Errorf("the host's PATCH settings = %d %s", rec.Code, rec.Body)
	}
	if rec := get(t, h, "/ws/room/old"); rec.Code != http.StatusNotFound {
		t.Errorf("socket of an old room = %d", rec.Code)
	}

	// Over the socket, a guest's request of a library song is named from the index.
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/room/"+host.Room.ID+"?token="+ada.GuestToken, "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	read := func() (m struct {
		Type    string
		Payload json.RawMessage
	},
	) {
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		if err := websocket.JSON.Receive(ws, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := read(); m.Type != "room.snapshot" {
		t.Fatalf("first message = %s", m.Type)
	}
	if err := websocket.JSON.Send(ws, map[string]any{"type": "queue.add", "payload": map[string]string{"sourceType": "local", "songId": "01JF8Z5Q4N2V7XK3M9T6R8W0YD"}}); err != nil {
		t.Fatal(err)
	}
	m := read()
	var u party.QueueUpdate
	if err := json.Unmarshal(m.Payload, &u); err != nil || m.Type != "queue.updated" || u.Current == nil ||
		u.Current.Title != "Zib Zab" || u.Current.Artist != "Quorple" || u.Current.SingerName != "Ada" {
		t.Errorf("%s %s", m.Type, m.Payload)
	}
}

func TestJoinURL(t *testing.T) {
	lan := lanIP()
	for _, tc := range []struct {
		host string
		tls  bool
		want string
	}{
		{"192.168.1.5:8080", false, "http://192.168.1.5:8080/remote?room=KR4F"},
		{"encore.lan", true, "https://encore.lan/remote?room=KR4F"},
		{"localhost:3000", false, "http://" + hostOr(lan, "localhost") + ":3000/remote?room=KR4F"},
		{"127.0.0.1:8080", false, "http://" + hostOr(lan, "127.0.0.1") + ":8080/remote?room=KR4F"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/rooms", nil)
		r.Host = tc.host
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if got := joinURL(r, "KR4F"); got != tc.want {
			t.Errorf("joinURL(%s) = %s, want %s", tc.host, got, tc.want)
		}
	}
}

func hostOr(lan, fallback string) string {
	if lan == "" {
		return fallback
	}
	return lan
}
