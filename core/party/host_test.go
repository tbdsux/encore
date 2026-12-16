package party

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHostPIN(t *testing.T) {
	store := MemoryStore{}
	h := NewHub(songs, store)
	at := time.UnixMilli(1_000_000)
	h.now = func() time.Time { return at }
	ctx := t.Context()

	// PIN off: anyone hosts, and anyone gets a host token.
	host, _, err := h.Host("", nil, "")
	if err != nil || h.PINEnabled() {
		t.Fatalf("Host with the PIN off: %v", err)
	}
	other, _, _ := h.Host("", nil, "")
	if tok, err := h.HostToken("x", "", ""); err != nil || !h.ValidHostToken(tok.Token) {
		t.Errorf("HostToken with the PIN off = %+v, %v", tok, err)
	}

	// The host turns the PIN on: it stays host; the other host and every earlier token don't.
	pin := "4821"
	s, err := h.UpdateSettings(ctx, host.Room.ID, host.GuestToken, SettingsUpdate{HostPinEnabled: new(true), HostPin: &pin})
	if err != nil || !s.HostPinEnabled || !h.PINEnabled() {
		t.Fatalf("turn the PIN on = %+v, %v", s, err)
	}
	if g, _ := h.guest(host.GuestID); g.DeviceRole != RoleHost {
		t.Errorf("the host who set the PIN is now %s", g.DeviceRole)
	}
	if g, _ := h.guest(other.GuestID); g.DeviceRole != RoleGuest {
		t.Errorf("a host without the PIN is still %s", g.DeviceRole)
	}
	if h.ValidHostToken(host.HostToken.Token) {
		t.Error("a host token from before the PIN still works")
	}
	if _, _, err := h.Host(host.HostToken.Token, nil, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("Host with a token from before the PIN: %v", err)
	}
	if strings.Contains(store[settingPIN], pin) {
		t.Errorf("the PIN is stored as is: %q", store[settingPIN])
	}

	// Wrong guesses: a few a minute, then a lockout for that address only.
	for i := range pinTries - 1 {
		if _, err := h.HostToken("phone", "0000", ""); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("wrong guess %d: %v", i+1, err)
		}
	}
	var locked *LockedOutError
	if _, err := h.HostToken("phone", "0000", ""); !errors.As(err, &locked) || locked.RetryAfter != pinLockout {
		t.Fatalf("guess %d: %v, want a lockout", pinTries, err)
	}
	if _, err := h.HostToken("phone", pin, ""); !errors.As(err, &locked) {
		t.Errorf("the right PIN while locked out: %v", err)
	}
	if _, err := h.HostToken("phone", "12a4", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("a PIN that isn't 4 digits: %v", err)
	}
	tok, err := h.HostToken("laptop", pin, "")
	if err != nil || !h.ValidHostToken(tok.Token) || !tok.ExpiresAt.Equal(at.Add(HostTokenTTL)) {
		t.Fatalf("the right PIN from another address = %+v, %v", tok, err)
	}
	at = at.Add(pinLockout)
	if _, err := h.HostToken("phone", pin, ""); err != nil {
		t.Errorf("the right PIN after the lockout: %v", err)
	}

	// Wrong guesses a minute apart never lock out.
	for i := range 2 * pinTries {
		if _, err := h.HostToken("slow", "0000", ""); !errors.Is(err, ErrWrongPIN) {
			t.Fatalf("slow guess %d: %v", i+1, err)
		}
		if i%(pinTries-1) == pinTries-2 {
			at = at.Add(pinWindow + time.Second)
		}
	}

	// A phone with the token becomes host under its own name.
	phone, _, err := h.Host(tok.Token, &Profile{Nickname: "Ada", Avatar: Avatar{"🦊", "#fa8746"}}, "")
	if g, _ := h.guest(phone.GuestID); err != nil || g.DeviceRole != RoleHost || g.Nickname != "Ada" || phone.HostToken == nil {
		t.Errorf("Host from a phone = %+v (%+v), %v", phone, g, err)
	}
	if _, _, err := h.Host("", nil, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("Host with no token: %v", err)
	}

	// Room commands follow the roles: the host who lost the role can't remove a guest's song.
	ben, _ := h.Join(host.Room.ID, Profile{Nickname: "Ben", Avatar: Avatar{"🐙", "#68cbfb"}})
	h.mu.Lock()
	as := func(s Session) Guest { g, _ := h.guest(s.GuestID); return g }
	h.add(ctx, as(ben), QueueAdd{SourceType: "local", SongID: "s1"}) // starts at once
	h.add(ctx, as(ben), QueueAdd{SourceType: "local", SongID: "s2"})
	bens := h.room.queue[0].ID
	if h.remove(as(other), bens) || !h.remove(as(phone), bens) {
		t.Errorf("remove Ben's song: the old host could, or the phone with the PIN couldn't (queue %s)", ids(h.room.queue))
	}
	h.mu.Unlock()

	// A guest who hosts with their guest token stays the same guest, now a host.
	guests := len(h.room.guests)
	promoted, _, err := h.Host(tok.Token, &Profile{Nickname: "Ignored", Avatar: Avatar{"🦊", "#fa8746"}}, ben.GuestToken)
	if g, _ := h.guest(ben.GuestID); err != nil || promoted.GuestID != ben.GuestID || promoted.GuestToken != ben.GuestToken ||
		g.DeviceRole != RoleHost || g.Nickname != "Ben" || len(h.room.guests) != guests || promoted.HostToken == nil {
		t.Errorf("Ben hosts with his token = %+v (%+v, %d guests), %v", promoted, g, len(h.room.guests), err)
	}
	if _, _, err := h.Host(tok.Token, &Profile{Nickname: " ", Avatar: Avatar{"🦊", "#fa8746"}}, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("Host with no name: %v", err)
	}

	// A current token renews; tokens expire.
	renewed, err := h.HostToken("laptop", "", tok.Token)
	if err != nil || !h.ValidHostToken(renewed.Token) {
		t.Errorf("renew = %+v, %v", renewed, err)
	}
	if _, err := h.HostToken("laptop", "0000", tok.Token); !errors.Is(err, ErrWrongPIN) {
		t.Errorf("a wrong PIN sent with a current token: %v", err)
	}
	at = at.Add(HostTokenTTL - time.Minute) // past tok's end, not renewed's
	if h.ValidHostToken(tok.Token) {
		t.Error("an expired token works")
	}
	if _, err := h.HostToken("laptop", "", tok.Token); !errors.Is(err, ErrInvalid) {
		t.Errorf("renew an expired token: %v", err)
	}

	// A restart keeps the PIN and the key that signs tokens: the host needn't type the PIN again.
	restarted := NewHub(songs, store)
	restarted.now = h.now
	if !restarted.PINEnabled() || !restarted.ValidHostToken(renewed.Token) {
		t.Fatalf("after a restart: PIN on %v, token works %v", restarted.PINEnabled(), restarted.ValidHostToken(renewed.Token))
	}
	again, created, err := restarted.Host(renewed.Token, nil, "")
	if err != nil || !created || !again.Room.Settings.HostPinEnabled {
		t.Errorf("host the new room = %+v, %v", again, err)
	}
	if _, err := restarted.HostToken("phone", "0000", ""); !errors.Is(err, ErrWrongPIN) {
		t.Errorf("a wrong PIN after a restart: %v", err)
	}

	// A new PIN ends the old one's tokens; turning it off lets anyone host again.
	newPIN := "1357"
	if _, err := restarted.UpdateSettings(ctx, again.Room.ID, again.GuestToken, SettingsUpdate{HostPin: &newPIN}); err != nil {
		t.Fatal(err)
	}
	if restarted.ValidHostToken(renewed.Token) {
		t.Error("a token of the old PIN still works")
	}
	if _, err := restarted.HostToken("x", pin, ""); !errors.Is(err, ErrWrongPIN) {
		t.Errorf("the old PIN: %v", err)
	}
	if _, err := restarted.UpdateSettings(ctx, again.Room.ID, again.GuestToken, SettingsUpdate{HostPinEnabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := restarted.Host("", nil, ""); err != nil || restarted.PINEnabled() || store[settingPIN] != "" {
		t.Errorf("Host with the PIN off again: %v (stored %q)", err, store[settingPIN])
	}
}
