package party

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Errors the Hub's methods return.
var (
	ErrNoRoom    = errors.New("no such room")
	ErrForbidden = errors.New("only the host can do that")
	ErrInvalid   = errors.New("invalid request")
)

// Avatar is a guest's emoji on a colour (openapi.yaml#/components/schemas/Avatar).
type Avatar struct {
	Emoji string `json:"emoji"`
	Color string `json:"color"`
}

// Profile is what a guest joins with (JoinRequest, and asyncapi's GuestProfile).
type Profile struct {
	Nickname   string `json:"nickname"`
	Avatar     Avatar `json:"avatar"`
	DeviceRole string `json:"deviceRole,omitempty"`
}

// Guest is one person or screen in the room (asyncapi.yaml#/components/schemas/Guest).
type Guest struct {
	ID         string `json:"id"`
	Nickname   string `json:"nickname"`
	Avatar     Avatar `json:"avatar"`
	DeviceRole string `json:"deviceRole"`
}

// Device roles.
const (
	RoleGuest = "guest"
	RoleHost  = "host"
	RoleStage = "stage"
)

// Settings are a room's settings (openapi.yaml#/components/schemas/RoomSettings).
type Settings struct {
	// FairRotation queues each request after every singer's earlier turns (round-robin by
	// singer); off, requests queue in the order they come (FIFO).
	FairRotation        bool   `json:"fairRotation"`
	HostPinEnabled      bool   `json:"hostPinEnabled"`
	AllowGuestDownloads bool   `json:"allowGuestDownloads"`
	StageTheme          string `json:"stageTheme"`
}

// SettingsUpdate changes the settings it sets (RoomSettingsUpdate).
type SettingsUpdate struct {
	FairRotation        *bool   `json:"fairRotation"`
	HostPinEnabled      *bool   `json:"hostPinEnabled"`
	HostPin             *string `json:"hostPin"`
	AllowGuestDownloads *bool   `json:"allowGuestDownloads"`
	StageTheme          *string `json:"stageTheme"`
}

// Room is the room's REST shape (openapi.yaml#/components/schemas/Room); the Hub leaves JoinURL
// to the API, which knows the address guests reach it at.
type Room struct {
	ID       string   `json:"id"`
	Code     string   `json:"code"`
	JoinURL  string   `json:"joinUrl"`
	Settings Settings `json:"settings"`
}

// Session is a joined guest's identity (JoinResponse): the token reconnects the WebSocket as them.
type Session struct {
	GuestID    string `json:"guestId"`
	GuestToken string `json:"guestToken"`
	Room       Room   `json:"room"`
}

// OnlineCandidate is an online track queued to play live (openapi.yaml's OnlineCandidate).
type OnlineCandidate struct {
	ID              string `json:"id"`
	URL             string `json:"url"`
	Title           string `json:"title"`
	Channel         string `json:"channel,omitempty"`
	DurationMs      int64  `json:"durationMs,omitempty"`
	ThumbnailURL    string `json:"thumbnailUrl,omitempty"`
	HasSyncedLyrics *bool  `json:"hasSyncedLyrics,omitempty"`
	KaraokeVideo    *bool  `json:"karaokeVideo,omitempty"`
}

// QueueItem is one requested song (asyncapi.yaml#/components/schemas/QueueItem).
type QueueItem struct {
	ID              string           `json:"id"`
	GuestID         string           `json:"guestId"`
	SingerName      string           `json:"singerName"`
	SourceType      string           `json:"sourceType"`
	SongID          string           `json:"songId,omitempty"`
	OnlineCandidate *OnlineCandidate `json:"onlineCandidate,omitempty"`
	Title           string           `json:"title"`
	Artist          string           `json:"artist,omitempty"`
	DuetPartnerID   string           `json:"duetPartnerId,omitempty"`
	KeyShift        int              `json:"keyShift"`
	VocalPreset     string           `json:"vocalPreset"`
}

// QueueAdd is the queue.add payload.
type QueueAdd struct {
	SourceType      string           `json:"sourceType"`
	SongID          string           `json:"songId"`
	OnlineCandidate *OnlineCandidate `json:"onlineCandidate"`
	SingerName      string           `json:"singerName"`
	DuetPartnerID   string           `json:"duetPartnerId"`
	KeyShift        int              `json:"keyShift"`
	VocalPreset     string           `json:"vocalPreset"`
}

// StemGains are linear gains per stem.
type StemGains struct {
	Instrumental float64 `json:"instrumental"`
	Backing      float64 `json:"backing"`
	Lead         float64 `json:"lead"`
}

// Playback is the shared clock (asyncapi.yaml#/components/schemas/PlaybackState): the media
// position at ServerTimestampMs, which the hub stamps with its own clock.
type Playback struct {
	Status            string          `json:"status"`
	SongID            *string         `json:"songId"`
	MediaPosMs        float64         `json:"mediaPosMs"`
	ServerTimestampMs float64         `json:"serverTimestampMs"`
	Tempo             float64         `json:"tempo"`
	KeyShift          int             `json:"keyShift"`
	StemGains         StemGains       `json:"stemGains"`
	LyricOffsetMs     int             `json:"lyricOffsetMs"`
	Theme             string          `json:"theme"`
	RubyGuide         json.RawMessage `json:"rubyGuide"`
}

// Snapshot is the full room state (asyncapi.yaml#/components/schemas/RoomSnapshot).
type Snapshot struct {
	RoomID   string      `json:"roomId"`
	Settings Settings    `json:"settings"`
	Guests   []Guest     `json:"guests"`
	Queue    []QueueItem `json:"queue"`
	Current  *QueueItem  `json:"current"`
	Playback Playback    `json:"playback"`
}

// QueueUpdate is the queue.updated payload.
type QueueUpdate struct {
	Items   []QueueItem `json:"items"`
	NextUp  *QueueItem  `json:"nextUp"`
	Current *QueueItem  `json:"current"`
}

// maxQueue bounds the queue, so one guest can't fill the hub's memory.
const maxQueue = 500

// Hub runs this server's party room: one per living room, created by the first host and kept
// until the server stops.
// shortcut: in memory only; a restart starts a new room, which guests' phones join again by
// themselves. Persist it in core/index if parties must outlive restarts.
type Hub struct {
	// Song names a library song for queue.add: its title and artist, or an error for none.
	Song func(ctx context.Context, id string) (title, artist string, err error)

	mu   sync.Mutex
	room *room
	now  func() time.Time
}

type room struct {
	id, code string
	settings Settings
	guests   []Guest
	tokens   map[string]string // guest token → guest id
	queue    []QueueItem
	current  *QueueItem
	playback Playback
	clients  map[*client]bool
	lastID   int
}

// NewHub returns a hub with no room yet; song names library songs (see Hub.Song).
func NewHub(song func(ctx context.Context, id string) (title, artist string, err error)) *Hub {
	return &Hub{Song: song, now: time.Now}
}

// host is the profile a host session joins with: the Controller queues songs under it.
var host = Profile{Nickname: "Host", Avatar: Avatar{Emoji: "🎤", Color: "#f6c159"}, DeviceRole: RoleHost}

// Host returns a new host session for the active room, starting the room when there is none
// (created true).
// shortcut: whoever asks becomes a host, as the plan's PIN-off default trusts the LAN; the host
// PIN gates this once it lands.
func (h *Hub) Host() (s Session, created bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.room == nil {
		h.room = &room{
			id:       randomHex(8),
			code:     roomCode(),
			settings: Settings{FairRotation: true, StageTheme: "lyrics_first"},
			tokens:   map[string]string{},
			clients:  map[*client]bool{},
		}
		h.room.playback = h.idle()
		created = true
	}
	return h.join(host), created
}

// Active returns the active room.
func (h *Hub) Active() (Room, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.room == nil {
		return Room{}, false
	}
	return h.room.rest(), true
}

// Join adds a guest to room roomID and returns their session.
func (h *Hub) Join(roomID string, p Profile) (Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.room == nil || h.room.id != roomID {
		return Session{}, ErrNoRoom
	}
	p.DeviceRole = RoleGuest
	p, ok := validProfile(p)
	if !ok {
		return Session{}, ErrInvalid
	}
	s := h.join(p)
	h.broadcast("room.snapshot", h.snapshot()) // everyone sees the new guest's avatar
	return s, nil
}

// UpdateSettings changes room roomID's settings for the host whose token this is.
func (h *Hub) UpdateSettings(roomID, token string, u SettingsUpdate) (Settings, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.room == nil || h.room.id != roomID {
		return Settings{}, ErrNoRoom
	}
	if g, ok := h.guest(h.room.tokens[token]); !ok || g.DeviceRole != RoleHost {
		return Settings{}, ErrForbidden
	}
	// shortcut: no host PIN yet; it lands with host-only access control.
	if u.HostPinEnabled != nil && *u.HostPinEnabled || u.HostPin != nil ||
		u.StageTheme != nil && !slices.Contains(stageThemes, *u.StageTheme) {
		return Settings{}, ErrInvalid
	}
	s := &h.room.settings
	if u.FairRotation != nil {
		s.FairRotation = *u.FairRotation
	}
	if u.AllowGuestDownloads != nil {
		s.AllowGuestDownloads = *u.AllowGuestDownloads
	}
	if u.StageTheme != nil {
		s.StageTheme = *u.StageTheme
		h.room.playback.Theme = *u.StageTheme
	}
	h.broadcast("room.snapshot", h.snapshot())
	return *s, nil
}

// join adds a guest with profile p; h.mu is held.
func (h *Hub) join(p Profile) Session {
	r := h.room
	g := Guest{ID: r.nextID("g"), Nickname: p.Nickname, Avatar: p.Avatar, DeviceRole: p.DeviceRole}
	r.guests = append(r.guests, g)
	token := randomHex(16)
	r.tokens[token] = g.ID
	return Session{GuestID: g.ID, GuestToken: token, Room: r.rest()}
}

func (r *room) rest() Room {
	return Room{ID: r.id, Code: r.code, Settings: r.settings}
}

func (r *room) nextID(prefix string) string {
	r.lastID++
	return prefix + strconv.Itoa(r.lastID)
}

func (h *Hub) guest(id string) (Guest, bool) {
	i := slices.IndexFunc(h.room.guests, func(g Guest) bool { return g.ID == id })
	if i < 0 {
		return Guest{}, false
	}
	return h.room.guests[i], true
}

// snapshot is the room state, its clock moved to now; h.mu is held.
func (h *Hub) snapshot() Snapshot {
	r := h.room
	return Snapshot{
		RoomID:   r.id,
		Settings: r.settings,
		Guests:   append([]Guest{}, r.guests...), // [] when empty: the contract's arrays are never null
		Queue:    append([]QueueItem{}, r.queue...),
		Current:  r.current,
		Playback: h.clock(),
	}
}

func (h *Hub) queueUpdate() QueueUpdate {
	u := QueueUpdate{Items: append([]QueueItem{}, h.room.queue...), Current: h.room.current}
	if len(u.Items) > 0 {
		u.NextUp = &u.Items[0]
	}
	return u
}

// clock is the room's playback with its position moved on to now, so a client can run it from
// the moment it arrives.
func (h *Hub) clock() Playback {
	p := h.room.playback
	now := msOf(h.now())
	if p.Status == "playing" {
		p.MediaPosMs += (now - p.ServerTimestampMs) * p.Tempo
	}
	p.ServerTimestampMs = now
	return p
}

// idle is the clock with nothing playing; h.room is set.
func (h *Hub) idle() Playback {
	return Playback{
		Status: "idle", ServerTimestampMs: msOf(h.now()), Tempo: 1,
		StemGains: StemGains{1, 1, 1}, Theme: h.room.settings.StageTheme,
	}
}

func msOf(t time.Time) float64 { return float64(t.UnixMicro()) / 1000 }

// start makes item (or nothing) the song being sung, its clock loading from the top.
func (h *Hub) start(item *QueueItem) {
	r := h.room
	r.current = item
	p := h.idle()
	p.StemGains = r.playback.StemGains // stem levels carry over, as the player's do
	if item != nil {
		p.Status = "loading"
		if item.SongID != "" {
			p.SongID = &item.SongID
		}
		p.KeyShift = item.KeyShift
	}
	r.playback = p
}

// add queues a request from guest g (see insertAt); false if it was refused.
func (h *Hub) add(ctx context.Context, g Guest, a QueueAdd) bool {
	r := h.room
	if g.DeviceRole == RoleStage || len(r.queue) >= maxQueue {
		return false
	}
	item, ok := h.requested(ctx, g, a)
	if !ok {
		return false
	}
	item.ID = r.nextID("q")
	if r.current == nil { // nothing playing: it starts now
		h.start(&item)
		return true
	}
	at := insertAt(r.queue, r.current, item, r.settings.FairRotation)
	r.queue = slices.Insert(r.queue, at, item)
	return true
}

// requested checks a queue.add and fills in its song's title and artist.
func (h *Hub) requested(ctx context.Context, g Guest, a QueueAdd) (QueueItem, bool) {
	item := QueueItem{
		GuestID: g.ID, SingerName: g.Nickname, SourceType: a.SourceType,
		KeyShift: a.KeyShift, VocalPreset: cmp.Or(a.VocalPreset, "full_backing"),
	}
	if a.SingerName != "" {
		item.SingerName = strings.TrimSpace(a.SingerName)
	}
	if !validName(item.SingerName) || a.KeyShift < -12 || a.KeyShift > 12 ||
		!slices.Contains([]string{"full_backing", "guide_vocals", "acapella"}, item.VocalPreset) {
		return item, false
	}
	if _, ok := h.guest(a.DuetPartnerID); ok {
		item.DuetPartnerID = a.DuetPartnerID
	}
	switch a.SourceType {
	case "local":
		if h.Song == nil || a.SongID == "" {
			return item, false
		}
		title, artist, err := h.Song(ctx, a.SongID)
		if err != nil {
			return item, false
		}
		item.SongID, item.Title, item.Artist = a.SongID, title, artist
	case "online_live":
		c := a.OnlineCandidate
		if c == nil || c.ID == "" || strings.TrimSpace(c.Title) == "" || !webURL(c.URL) ||
			c.ThumbnailURL != "" && !webURL(c.ThumbnailURL) {
			return item, false
		}
		item.OnlineCandidate, item.Title, item.Artist = c, c.Title, c.Channel
	default:
		return item, false
	}
	return item, true
}

// insertAt is where item goes in queue: last in FIFO order; with fair rotation, a singer's nth
// request is in round n (the song they sing now counting as their first), and goes after every
// request of its round or an earlier one. Requests moved by hand keep their places.
func insertAt(queue []QueueItem, current *QueueItem, item QueueItem, fair bool) int {
	if !fair {
		return len(queue)
	}
	turns := map[string]int{}
	if current != nil {
		turns[singer(*current)]++
	}
	rounds := make([]int, len(queue))
	for i, q := range queue {
		rounds[i] = turns[singer(q)]
		turns[singer(q)]++
	}
	round := turns[singer(item)]
	for i, r := range rounds {
		if r > round {
			return i
		}
	}
	return len(queue)
}

// singer tells singers apart for the rotation by name: the host queues songs for others too.
func singer(item QueueItem) string {
	return strings.ToLower(strings.TrimSpace(item.SingerName))
}

// remove takes item id out of the queue, for its requester or the host.
func (h *Hub) remove(g Guest, id string) bool {
	r := h.room
	i := slices.IndexFunc(r.queue, func(q QueueItem) bool { return q.ID == id })
	if i < 0 || g.DeviceRole != RoleHost && r.queue[i].GuestID != g.ID {
		return false
	}
	r.queue = slices.Delete(r.queue, i, i+1)
	return true
}

// reorder moves item id to index to. The host moves any request anywhere; a guest only swaps
// the order of their own requests, within the places they hold, so nobody else's turn moves.
func (h *Hub) reorder(g Guest, id string, to int) bool {
	q := h.room.queue
	from := slices.IndexFunc(q, func(it QueueItem) bool { return it.ID == id })
	if from < 0 || to < 0 || to >= len(q) {
		return false
	}
	if g.DeviceRole == RoleHost {
		item := q[from]
		h.room.queue = slices.Insert(slices.Delete(q, from, from+1), to, item)
		return true
	}
	var slots []int
	var mine []QueueItem
	for i, it := range q {
		if it.GuestID == g.ID {
			slots = append(slots, i)
			mine = append(mine, it)
		}
	}
	a, b := slices.Index(slots, from), slices.Index(slots, to)
	if a < 0 || b < 0 {
		return false
	}
	item := mine[a]
	mine = slices.Insert(slices.Delete(mine, a, a+1), b, item)
	for i, slot := range slots {
		q[slot] = mine[i]
	}
	return true
}

// next starts the next request, or nothing when the queue is empty.
func (h *Hub) next() {
	r := h.room
	if len(r.queue) == 0 {
		h.start(nil)
		return
	}
	item := r.queue[0]
	r.queue = slices.Delete(r.queue, 0, 1)
	h.start(&item)
}

var stageThemes = []string{"classic", "lyrics_first", "arcade_pitch", "music_video"}

// setPlayback takes the host's playback state, stamped with the hub's clock.
func (h *Hub) setPlayback(p Playback) bool {
	finite := func(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
	if !slices.Contains([]string{"idle", "loading", "playing", "paused"}, p.Status) ||
		!finite(p.MediaPosMs) || p.MediaPosMs < 0 || !(p.Tempo >= 0.75 && p.Tempo <= 1.25) ||
		p.KeyShift < -12 || p.KeyShift > 12 || !finite(p.StemGains.Instrumental+p.StemGains.Backing+p.StemGains.Lead) ||
		p.StemGains.Instrumental < 0 || p.StemGains.Backing < 0 || p.StemGains.Lead < 0 {
		return false
	}
	if len(p.RubyGuide) == 0 {
		p.RubyGuide = nil
	}
	p.ServerTimestampMs = msOf(h.now())
	p.Theme = h.room.settings.StageTheme // the setting is the one source of the theme
	h.room.playback = p
	return true
}

func validProfile(p Profile) (Profile, bool) {
	p.Nickname = strings.TrimSpace(p.Nickname)
	p.Avatar.Emoji = strings.TrimSpace(p.Avatar.Emoji)
	ok := validName(p.Nickname) && p.Avatar.Emoji != "" && utf8.RuneCountInString(p.Avatar.Emoji) <= 16 &&
		hexColor.MatchString(p.Avatar.Color) && slices.Contains([]string{RoleGuest, RoleHost, RoleStage}, p.DeviceRole)
	return p, ok
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validName(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= 32
}

func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// codeLetters leave out look-alikes (0/O, 1/I/L) so the code reads well across a room.
const codeLetters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// roomCode is the short code the Stage shows beside its QR.
func roomCode() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = codeLetters[int(b[i])%len(codeLetters)]
	}
	return string(b)
}
