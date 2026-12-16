package party

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func songs(_ context.Context, id string) (string, string, error) {
	if !strings.HasPrefix(id, "s") {
		return "", "", errors.New("no such song")
	}
	return "Song " + id, "Artist", nil
}

func item(id, singerName string) QueueItem { return QueueItem{ID: id, SingerName: singerName} }

func ids(q []QueueItem) string {
	var s []string
	for _, it := range q {
		s = append(s, it.ID)
	}
	return strings.Join(s, " ")
}

func TestInsertAtRotation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current *QueueItem
		adds    []QueueItem
		fair    bool
		want    string
	}{
		{"fair: round-robin by singer", nil, []QueueItem{
			item("a1", "Ada"), item("a2", "Ada"), item("b1", "Ben"), item("a3", "Ada"), item("c1", "Cleo"), item("b2", "Ben"),
		}, true, "a1 b1 c1 a2 b2 a3"},
		{"fair: the singer on stage waits a round", new(item("now", "ada")), []QueueItem{
			item("a1", "Ada"), item("b1", "Ben"),
		}, true, "b1 a1"},
		{"fair: names match whatever their case", nil, []QueueItem{
			item("a1", "Ada"), item("a2", " ADA "), item("b1", "Ben"),
		}, true, "a1 b1 a2"},
		{"FIFO: in the order they come", new(item("now", "Ada")), []QueueItem{
			item("a1", "Ada"), item("a2", "Ada"), item("b1", "Ben"),
		}, false, "a1 a2 b1"},
	} {
		var q []QueueItem
		for _, it := range tc.adds {
			q = slices.Insert(q, insertAt(q, tc.current, it, tc.fair), it)
		}
		if got := ids(q); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// newRoom starts a room on a hub whose clock stands still at 1000 s, until moved; host is its host.
func newRoom(t *testing.T) (h *Hub, host Session, clock *time.Time) {
	t.Helper()
	h = NewHub(songs, nil)
	at := time.UnixMilli(1_000_000)
	h.now = func() time.Time { return at }
	host, created, err := h.Host("", nil, "")
	if err != nil || !created || host.Room.Code == "" || len(host.Room.Code) != 4 || host.HostToken == nil {
		t.Fatalf("Host() = %+v, created %v, %v", host, created, err)
	}
	return h, host, &at
}

func TestPermissions(t *testing.T) {
	h, host, _ := newRoom(t)
	ada, err := h.Join(host.Room.ID, Profile{Nickname: "Ada", Avatar: Avatar{"🦊", "#fa8746"}})
	if err != nil {
		t.Fatal(err)
	}
	ben, _ := h.Join(host.Room.ID, Profile{Nickname: "Ben", Avatar: Avatar{"🐙", "#68cbfb"}})
	guest := func(s Session) Guest { g, _ := h.guest(s.GuestID); return g }
	ctx := t.Context()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.add(ctx, guest(ada), QueueAdd{SourceType: "local", SongID: "s0"}) // nothing playing: starts now
	h.room.settings.FairRotation = false
	for _, add := range []struct {
		who Session
		id  string
	}{{ada, "s1"}, {ben, "s2"}, {ada, "s3"}, {ben, "s4"}, {ada, "s5"}} {
		if !h.add(ctx, guest(add.who), QueueAdd{SourceType: "local", SongID: add.id}) {
			t.Fatalf("add %s refused", add.id)
		}
	}
	if h.room.current == nil || h.room.current.Title != "Song s0" || ids(h.room.queue) != "q5 q6 q7 q8 q9" {
		t.Fatalf("current %+v, queue %s", h.room.current, ids(h.room.queue))
	}

	// A guest swaps their own requests within the places they hold; Ben's turns stay put.
	if !h.reorder(guest(ada), "q9", 0) || ids(h.room.queue) != "q9 q6 q5 q8 q7" {
		t.Errorf("Ada moves her last song first: %s", ids(h.room.queue))
	}
	for _, refused := range []struct {
		name string
		ok   bool
	}{
		{"Ada moves Ben's song", h.reorder(guest(ada), "q6", 0)},
		{"Ada moves hers into Ben's place", h.reorder(guest(ada), "q9", 1)},
		{"Ada removes Ben's song", h.remove(guest(ada), "q6")},
		{"a move past the end", h.reorder(guest(host), "q6", 5)},
		{"an unknown song", h.add(ctx, guest(ada), QueueAdd{SourceType: "local", SongID: "x"})},
		{"a song with no source", h.add(ctx, guest(ada), QueueAdd{SourceType: "local"})},
		{"a key too far", h.add(ctx, guest(ada), QueueAdd{SourceType: "local", SongID: "s1", KeyShift: 13})},
		{"an online track of no link", h.add(ctx, guest(ada), QueueAdd{SourceType: "online_live", OnlineCandidate: &OnlineCandidate{ID: "x", Title: "T", URL: "javascript:alert(1)"}})},
	} {
		if refused.ok {
			t.Errorf("%s: allowed", refused.name)
		}
	}
	if ids(h.room.queue) != "q9 q6 q5 q8 q7" {
		t.Errorf("refused changes changed the queue: %s", ids(h.room.queue))
	}
	if !h.remove(guest(ada), "q5") || !h.remove(guest(host), "q6") || !h.reorder(guest(host), "q7", 0) || ids(h.room.queue) != "q7 q9 q8" {
		t.Errorf("Ada removes hers, the host removes and moves anyone's: %s", ids(h.room.queue))
	}
	if !h.add(ctx, guest(ben), QueueAdd{
		SourceType: "online_live", SingerName: "Ben & Cleo", KeyShift: -2,
		OnlineCandidate: &OnlineCandidate{ID: "abc", URL: "https://youtu.be/abc", Title: "Live One", Channel: "Chan"},
	}) {
		t.Fatal("online add refused")
	}
	if last := h.room.queue[len(h.room.queue)-1]; last.Title != "Live One" || last.Artist != "Chan" ||
		last.SingerName != "Ben & Cleo" || last.KeyShift != -2 || last.VocalPreset != "full_backing" || last.GuestID != ben.GuestID {
		t.Errorf("online item = %+v", last)
	}
}

func TestJoinAndSettings(t *testing.T) {
	h, host, _ := newRoom(t)
	if again, created, _ := h.Host("", nil, ""); created || again.Room.ID != host.Room.ID || again.GuestToken == host.GuestToken {
		t.Errorf("second Host() = %+v, created %v: want the same room, a new token", again, created)
	}
	ok := Profile{Nickname: " Ada ", Avatar: Avatar{"🦊", "#fa8746"}}
	if s, err := h.Join(host.Room.ID, ok); err != nil || s.GuestToken == "" || h.room.guests[len(h.room.guests)-1].Nickname != "Ada" {
		t.Errorf("Join = %+v, %v", s, err)
	}
	if _, err := h.Join("nope", ok); !errors.Is(err, ErrNoRoom) {
		t.Errorf("Join of another room: %v", err)
	}
	for _, bad := range []Profile{
		{Nickname: "  ", Avatar: ok.Avatar},
		{Nickname: strings.Repeat("a", 33), Avatar: ok.Avatar},
		{Nickname: "Ada", Avatar: Avatar{"", "#fa8746"}},
		{Nickname: "Ada", Avatar: Avatar{"🦊", "red"}},
	} {
		if _, err := h.Join(host.Room.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("Join(%+v): %v", bad, err)
		}
	}
	guest, _ := h.Join(host.Room.ID, ok)
	off, classic := false, "classic"
	ctx := t.Context()
	if _, err := h.UpdateSettings(ctx, host.Room.ID, guest.GuestToken, SettingsUpdate{FairRotation: &off}); !errors.Is(err, ErrForbidden) {
		t.Errorf("a guest changes settings: %v", err)
	}
	s, err := h.UpdateSettings(ctx, host.Room.ID, host.GuestToken, SettingsUpdate{FairRotation: &off, StageTheme: &classic})
	if err != nil || s.FairRotation || s.StageTheme != "classic" || h.room.playback.Theme != "classic" {
		t.Errorf("UpdateSettings = %+v, %v; playback theme %q", s, err, h.room.playback.Theme)
	}
	on, odd, short := true, "disco", "123"
	for _, u := range []SettingsUpdate{{HostPinEnabled: &on}, {StageTheme: &odd}, {HostPin: &short}, {HostPinEnabled: &off, HostPin: new("1234")}} {
		if _, err := h.UpdateSettings(ctx, host.Room.ID, host.GuestToken, u); !errors.Is(err, ErrInvalid) {
			t.Errorf("UpdateSettings(%+v): %v", u, err)
		}
	}
}

// socket is a test client of the room WebSocket.
type socket struct {
	t  *testing.T
	ws *websocket.Conn
}

func dial(t *testing.T, srv *httptest.Server, token string) *socket {
	t.Helper()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	if token != "" {
		url += "?token=" + token
	}
	ws, err := websocket.Dial(url, "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return &socket{t, ws}
}

// read returns the next message, failing the test after 2 s without one.
func (s *socket) read() message {
	s.t.Helper()
	_ = s.ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	var m message
	if err := websocket.JSON.Receive(s.ws, &m); err != nil {
		s.t.Fatalf("read: %v", err)
	}
	return m
}

// expect reads the next message, which must be of type typ, into v.
func (s *socket) expect(typ string, v any) {
	s.t.Helper()
	m := s.read()
	if m.Type != typ {
		s.t.Fatalf("got %s %s, want %s", m.Type, m.Payload, typ)
	}
	if err := json.Unmarshal(m.Payload, v); err != nil {
		s.t.Fatal(err)
	}
}

func (s *socket) send(typ string, payload any) {
	s.t.Helper()
	if err := websocket.JSON.Send(s.ws, map[string]any{"type": typ, "payload": payload}); err != nil {
		s.t.Fatal(err)
	}
}

func TestRoomSocket(t *testing.T) {
	h, host, clock := newRoom(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.ServeWS(w, r, host.Room.ID) {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	ada, _ := h.Join(host.Room.ID, Profile{Nickname: "Ada", Avatar: Avatar{"🦊", "#fa8746"}})

	controller := dial(t, srv, host.GuestToken)
	first := controller.read()
	if first.Type != "room.snapshot" || !strings.Contains(string(first.Payload), `"queue":[]`) {
		t.Fatalf("first message = %s %s: want a snapshot whose empty queue is []", first.Type, first.Payload)
	}
	var snap Snapshot
	_ = json.Unmarshal(first.Payload, &snap)
	if snap.RoomID != host.Room.ID || len(snap.Guests) != 2 || snap.Current != nil || snap.Playback.Status != "idle" {
		t.Fatalf("first snapshot = %+v", snap)
	}
	phone := dial(t, srv, ada.GuestToken)
	phone.expect("room.snapshot", &snap)
	stage := dial(t, srv, "")
	stage.expect("room.snapshot", &snap)

	// Ada queues a song: with nothing playing it starts, and every screen hears of it.
	phone.send("queue.add", QueueAdd{SourceType: "local", SongID: "s1"})
	for _, s := range []*socket{controller, phone, stage} {
		var u QueueUpdate
		s.expect("queue.updated", &u)
		if u.Current == nil || u.Current.Title != "Song s1" || u.Current.SingerName != "Ada" || len(u.Items) != 0 || u.NextUp != nil {
			t.Fatalf("queue.updated = %+v", u)
		}
		var p Playback
		s.expect("playback.state", &p)
		if p.Status != "loading" || p.SongID == nil || *p.SongID != "s1" {
			t.Fatalf("playback after the start = %+v", p)
		}
	}
	phone.send("queue.add", QueueAdd{SourceType: "local", SongID: "s2"})
	var u QueueUpdate
	for _, s := range []*socket{controller, phone, stage} {
		s.expect("queue.updated", &u)
		if len(u.Items) != 1 || u.NextUp == nil || u.NextUp.Title != "Song s2" {
			t.Fatalf("queue.updated = %+v", u)
		}
	}

	// The Controller's clock reaches every other screen, stamped by the hub; a guest's does not.
	phone.send("playback.state", Playback{Status: "paused", Tempo: 1})
	controller.send("playback.state", Playback{Status: "playing", MediaPosMs: 5000, ServerTimestampMs: 1, Tempo: 1.25, StemGains: StemGains{1, 1, 0.5}})
	var p Playback
	stage.expect("playback.state", &p)
	if p.Status != "playing" || p.MediaPosMs != 5000 || p.ServerTimestampMs != 1_000_000 || p.Tempo != 1.25 || p.Theme != "lyrics_first" || string(p.RubyGuide) != "null" {
		t.Fatalf("relayed playback = %+v", p)
	}
	phone.expect("playback.state", &p)

	// A woken phone reconnects with its token: one snapshot brings it up to date, its clock run
	// on to now (2 s later at 1.25×).
	*clock = clock.Add(2 * time.Second)
	_ = phone.ws.Close()
	phone = dial(t, srv, ada.GuestToken)
	phone.expect("room.snapshot", &snap)
	if snap.Current == nil || snap.Current.Title != "Song s1" || len(snap.Queue) != 1 ||
		snap.Playback.MediaPosMs != 7500 || snap.Playback.ServerTimestampMs != 1_002_000 {
		t.Fatalf("snapshot on reconnect = %+v", snap)
	}

	// Ada may not skip; the host may, and the next song starts.
	phone.send("playback.command", map[string]string{"action": "next"})
	controller.send("playback.command", map[string]string{"action": "next"})
	m := phone.read()
	if m.Type != "queue.updated" || !strings.Contains(string(m.Payload), `"items":[]`) || json.Unmarshal(m.Payload, &u) != nil {
		t.Fatalf("after next: %s %s", m.Type, m.Payload)
	}
	if u.Current == nil || u.Current.Title != "Song s2" || len(u.Items) != 0 {
		t.Fatalf("after next: %+v", u)
	}
	phone.expect("playback.state", &p)
	if p.Status != "loading" || p.MediaPosMs != 0 || p.StemGains.Lead != 0.5 {
		t.Fatalf("clock after next = %+v", p)
	}

	// A guest joining over the socket shows up on every screen.
	stage.send("guest.join", Profile{Nickname: "Stage", Avatar: Avatar{"📺", "#000000"}, DeviceRole: RoleHost})
	for {
		if m := stage.read(); m.Type == "room.snapshot" {
			_ = json.Unmarshal(m.Payload, &snap)
			break
		}
	}
	if g := snap.Guests[len(snap.Guests)-1]; g.Nickname != "Stage" || g.DeviceRole != RoleGuest {
		t.Errorf("joined over the socket as %+v: asking for host makes a guest", g)
	}

	// A token the room doesn't know gets no snapshot: the socket just closes.
	stranger := dial(t, srv, "not-a-token")
	_ = stranger.ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := websocket.JSON.Receive(stranger.ws, &m); err == nil {
		t.Errorf("an unknown token got %s", m.Type)
	}
}

// The snapshot the hub sends must match asyncapi.yaml's RoomSnapshot, which
// packages/protocol's tests check this file against.
func TestSnapshotContract(t *testing.T) {
	h, _, _ := newRoom(t)
	h.room.id, h.room.code = "r1", "KR4F"
	ada, _ := h.Join("r1", Profile{Nickname: "Ada", Avatar: Avatar{"🦊", "#fa8746"}})
	h.mu.Lock()
	g, _ := h.guest(ada.GuestID)
	h.add(t.Context(), g, QueueAdd{SourceType: "local", SongID: "s1"})
	h.add(t.Context(), g, QueueAdd{
		SourceType: "online_live", KeyShift: -2,
		OnlineCandidate: &OnlineCandidate{ID: "dQw4w9WgXcQ", URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Title: "Live One", Channel: "Chan", DurationMs: 200000},
	})
	h.setPlayback(Playback{Status: "playing", SongID: new("s1"), MediaPosMs: 1500, Tempo: 1, StemGains: StemGains{1, 1, 1}})
	got, err := json.MarshalIndent(h.snapshot(), "", "  ")
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join("..", "..", "packages", "protocol", "testdata", "room-snapshot.json")
	if os.Getenv("UPDATE_TESTDATA") != "" {
		if err := os.WriteFile(name, append(got, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(name) //nolint:gosec // the repo's own test data
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(want)) != string(got) {
		t.Errorf("snapshot changed; if on purpose, run UPDATE_TESTDATA=1 go test ./party:\n%s", got)
	}
}
