package party

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// client is one open WebSocket of the room.
type client struct {
	ctx     context.Context
	send    chan string // frames to write, in order
	drop    func()      // stops the writer, which closes the socket
	guestID string      // "" until it joins
}

// message is a frame on the room socket: `{ "type": ..., "payload": ... }`.
type message struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

const writeTimeout = 10 * time.Second

// ServeWS serves the room WebSocket (/ws/room/{roomId}) of the active room: it sends
// room.snapshot, then takes commands until the socket closes. A `token` query parameter from
// Join or Host reconnects as that guest; an unknown token gets no snapshot, its socket closed at
// once, which tells the client to join again. Answers false, having written nothing, when roomID
// is not the active room.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, roomID string) bool {
	if room, ok := h.Active(); !ok || room.ID != roomID {
		return false
	}
	token := r.URL.Query().Get("token")
	websocket.Server{
		// The caller checks the origin (core/api's same-site rule). x/net's default handshake would
		// refuse native apps, which send none.
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler:   func(ws *websocket.Conn) { h.serve(ws, token) },
	}.ServeHTTP(w, r)
	return true
}

func (h *Hub) serve(ws *websocket.Conn, token string) {
	ws.MaxPayloadBytes = 64 << 10
	quit := make(chan struct{})
	c := &client{ctx: ws.Request().Context(), send: make(chan string, 64), drop: sync.OnceFunc(func() { close(quit) })}
	h.mu.Lock()
	if id, ok := h.room.tokens[token]; ok {
		c.guestID = id
	} else if token != "" {
		h.mu.Unlock()
		_ = ws.Close()
		return
	}
	h.room.clients[c] = true
	h.sendTo(c, "room.snapshot", h.snapshot())
	h.mu.Unlock()

	done := make(chan struct{})
	go func() { // the writer: the only goroutine that writes to ws
		defer close(done)
		defer func() { _ = ws.Close() }() // also ends the reader below
		for {
			select {
			case frame, ok := <-c.send:
				if !ok {
					return
				}
				_ = ws.SetWriteDeadline(time.Now().Add(writeTimeout))
				if websocket.Message.Send(ws, frame) != nil {
					return
				}
			case <-quit:
				return
			}
		}
	}()
	for {
		var m message
		if err := websocket.JSON.Receive(ws, &m); err != nil {
			break
		}
		h.handle(c, m)
	}
	h.mu.Lock()
	delete(h.room.clients, c)
	close(c.send)
	h.mu.Unlock()
	<-done
}

// handle runs one command from c. Commands c may not run are dropped: the clients offer only
// what their user may do.
func (h *Hub) handle(c *client, m message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	g, joined := h.guest(c.guestID)
	switch m.Type {
	case "guest.join", "guest.update_profile":
		var p Profile
		if json.Unmarshal(m.Payload, &p) != nil {
			return
		}
		if p.DeviceRole == RoleHost && g.DeviceRole != RoleHost {
			p.DeviceRole = RoleGuest // a host is made by Host, not by asking
		}
		if p, ok := validProfile(p); ok {
			h.setProfile(c, joined, p)
		}
	case "queue.add":
		var a QueueAdd
		// Looks the song up under the lock: a quick indexed read, and it keeps adds in order.
		if joined && json.Unmarshal(m.Payload, &a) == nil {
			h.changeQueue(func() bool { return h.add(c.ctx, g, a) })
		}
	case "queue.remove":
		var p struct {
			QueueItemID string `json:"queueItemId"`
		}
		if joined && json.Unmarshal(m.Payload, &p) == nil {
			h.changeQueue(func() bool { return h.remove(g, p.QueueItemID) })
		}
	case "queue.reorder":
		var p struct {
			QueueItemID string `json:"queueItemId"`
			NewIndex    int    `json:"newIndex"`
		}
		if joined && json.Unmarshal(m.Payload, &p) == nil {
			h.changeQueue(func() bool { return h.reorder(g, p.QueueItemID, p.NewIndex) })
		}
	case "playback.command":
		var p struct {
			Action string `json:"action"`
		}
		// shortcut: only the host's `next`; the Controller plays the audio and runs its own
		// transport. Guests' live controls (plan §7.2) would relay the rest to it.
		if g.DeviceRole == RoleHost && json.Unmarshal(m.Payload, &p) == nil && p.Action == "next" {
			h.changeQueue(func() bool { h.next(); return true })
		}
	case "playback.state":
		var p Playback
		if g.DeviceRole == RoleHost && json.Unmarshal(m.Payload, &p) == nil && h.setPlayback(p) {
			h.broadcastExcept(c, "playback.state", h.clock())
		}
	default:
		slog.Debug("room: unknown message", "type", m.Type)
	}
}

// setProfile joins c as a new guest, or changes the profile of the guest it is.
func (h *Hub) setProfile(c *client, joined bool, p Profile) {
	if joined {
		i := slices.IndexFunc(h.room.guests, func(g Guest) bool { return g.ID == c.guestID })
		g := &h.room.guests[i]
		g.Nickname, g.Avatar, g.DeviceRole = p.Nickname, p.Avatar, p.DeviceRole
	} else {
		c.guestID = h.join(p).GuestID
	}
	h.broadcast("room.snapshot", h.snapshot())
}

// changeQueue runs change and, when it changed the queue, tells everyone the queue and the song
// being sung, and the clock when that song changed.
func (h *Hub) changeQueue(change func() bool) {
	current := h.room.current
	if !change() {
		return
	}
	h.broadcast("queue.updated", h.queueUpdate())
	if h.room.current != current {
		h.broadcast("playback.state", h.clock())
	}
}

func (h *Hub) broadcast(typ string, payload any) { h.broadcastExcept(nil, typ, payload) }

func (h *Hub) broadcastExcept(except *client, typ string, payload any) {
	for c := range h.room.clients {
		if c != except {
			h.sendTo(c, typ, payload)
		}
	}
}

// sendTo queues a frame for c; a client too far behind to take it is dropped, and reconnects.
func (h *Hub) sendTo(c *client, typ string, payload any) {
	b, err := json.Marshal(map[string]any{"type": typ, "payload": payload})
	if err != nil {
		slog.Error("room: encode", "type", typ, "err", err)
		return
	}
	select {
	case c.send <- string(b):
	default:
		c.drop()
	}
}
