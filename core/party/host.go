package party

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Store keeps the host PIN and the key that signs host tokens across restarts (core/index's
// settings), so a restart neither drops the PIN nor asks the host for it again.
type Store interface {
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// MemoryStore is a Store that lasts as long as the process: for servers with no library index.
type MemoryStore map[string]string

// Setting returns the value under key, "" for none.
func (m MemoryStore) Setting(_ context.Context, key string) (string, error) { return m[key], nil }

// SetSetting keeps value under key; "" removes it.
func (m MemoryStore) SetSetting(_ context.Context, key, value string) error {
	if value == "" {
		delete(m, key)
	} else {
		m[key] = value
	}
	return nil
}

const (
	settingPIN = "host_pin" // "<salt hex>:<PBKDF2 hex>"; none while the PIN is off
	settingKey = "host_key" // hex HMAC key of host tokens

	// HostTokenTTL is how long a host token lasts; the Controller renews it as it goes.
	HostTokenTTL = 24 * time.Hour

	pinIterations = 60_000
	// A client gets pinTries wrong guesses a minute, then waits pinLockout: 10,000 PINs take a
	// week from one address.
	pinTries   = 5
	pinWindow  = time.Minute
	pinLockout = 5 * time.Minute
)

// ErrWrongPIN is a guess that isn't the host PIN.
var ErrWrongPIN = errors.New("wrong host PIN")

// LockedOutError refuses guesses from a client that guessed wrong too often.
type LockedOutError struct{ RetryAfter time.Duration }

func (e *LockedOutError) Error() string {
	return fmt.Sprintf("too many wrong host PINs: try again in %s", e.RetryAfter.Round(time.Second))
}

// guesses counts one client's wrong PINs.
type guesses struct {
	wrong       int
	since       time.Time // start of the counting minute
	lockedUntil time.Time
}

var pinFormat = regexp.MustCompile(`^[0-9]{4}$`)

// loadAuth reads the PIN and the token key, making the key on first use. A store that can't be
// read locks hosting (no PIN matches) rather than dropping the PIN.
func (h *Hub) loadAuth(ctx context.Context) {
	pin, err := h.store.Setting(ctx, settingPIN)
	if err != nil {
		slog.Error("host PIN unreadable: nobody can become host until a restart", "err", err)
		pin = "locked:"
	}
	h.pin = pin
	key, err := h.store.Setting(ctx, settingKey)
	if err == nil && key == "" {
		key = randomHex(32)
		err = h.store.SetSetting(ctx, settingKey, key)
	}
	if h.key, _ = hex.DecodeString(key); err != nil || len(h.key) == 0 {
		slog.Warn("host token key not kept: hosts sign in again after a restart", "err", err)
		h.key, _ = hex.DecodeString(randomHex(32))
	}
}

// PINEnabled reports whether hosting needs the host PIN.
func (h *Hub) PINEnabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pin != ""
}

// epoch tells PINs apart: tokens signed under one stop working under the next; h.mu is held.
func (h *Hub) epoch() string {
	salt, _, _ := strings.Cut(h.pin, ":")
	return salt
}

// sign returns a host token good until exp; h.mu is held.
func (h *Hub) sign(exp time.Time) string {
	n := strconv.FormatInt(exp.Unix(), 10)
	return n + "." + base64.RawURLEncoding.EncodeToString(h.mac(n))
}

func (h *Hub) mac(exp string) []byte {
	m := hmac.New(sha256.New, h.key)
	m.Write([]byte("encore host " + exp + " " + h.epoch()))
	return m.Sum(nil)
}

// validToken reports whether token is a host token of the current PIN, not yet expired; h.mu is held.
func (h *Hub) validToken(token string) bool {
	exp, sig, ok := strings.Cut(token, ".")
	unix, err := strconv.ParseInt(exp, 10, 64)
	mac, err2 := base64.RawURLEncoding.DecodeString(sig)
	return ok && err == nil && err2 == nil && h.now().Before(time.Unix(unix, 0)) && hmac.Equal(mac, h.mac(exp))
}

// ValidHostToken reports whether token is a current host token.
func (h *Hub) ValidHostToken(token string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.validToken(token)
}

// HostToken exchanges the host PIN for a host token (POST /auth/host-pin), or, sent no PIN, renews
// token, a current one. A PIN sent is always checked, whatever token comes with it. client names
// the asker for the guess limit (its address). With the PIN off, anyone gets a token.
func (h *Hub) HostToken(client, pin, token string) (AuthToken, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if h.pin == "" || pin == "" && h.validToken(token) {
		return h.token(), nil
	}
	if !pinFormat.MatchString(pin) {
		return AuthToken{}, ErrInvalid
	}
	g := h.guesses[client]
	if g == nil {
		g = &guesses{since: now}
		h.guesses[client] = g
	}
	if now.Before(g.lockedUntil) {
		return AuthToken{}, &LockedOutError{g.lockedUntil.Sub(now)}
	}
	if !h.matches(pin) {
		if now.Sub(g.since) > pinWindow {
			g.wrong, g.since = 0, now
		}
		if g.wrong++; g.wrong >= pinTries {
			g.wrong, g.lockedUntil = 0, now.Add(pinLockout)
			return AuthToken{}, &LockedOutError{pinLockout}
		}
		h.forgetOldGuesses(now)
		return AuthToken{}, ErrWrongPIN
	}
	delete(h.guesses, client)
	return h.token(), nil
}

// token is a new host token; h.mu is held.
func (h *Hub) token() AuthToken {
	exp := h.now().Add(HostTokenTTL).Truncate(time.Second)
	return AuthToken{Token: h.sign(exp), ExpiresAt: exp.UTC()}
}

// matches compares pin with the stored PIN's hash in constant time; h.mu is held.
// shortcut: hashes under the hub's lock (about 6 ms), which the guess limit keeps rare; hash
// outside it if many clients guess at once.
func (h *Hub) matches(pin string) bool {
	salt, want, _ := strings.Cut(h.pin, ":")
	s, err := hex.DecodeString(salt)
	w, err2 := hex.DecodeString(want)
	return err == nil && err2 == nil && hmac.Equal(hashPIN(pin, s), w)
}

func hashPIN(pin string, salt []byte) []byte {
	k, err := pbkdf2.Key(sha256.New, pin, salt, pinIterations, 32)
	if err != nil {
		panic(err) // only for key lengths or iteration counts out of range
	}
	return k
}

// forgetOldGuesses drops the counts of clients neither counting nor locked out; h.mu is held.
func (h *Hub) forgetOldGuesses(now time.Time) {
	maps.DeleteFunc(h.guesses, func(_ string, g *guesses) bool {
		return now.Sub(g.since) > pinWindow && now.After(g.lockedUntil)
	})
}

// setPIN turns the host PIN on or changes it, or turns it off for "". Earlier host tokens stop
// working, and with a new PIN the room's hosts but keep (the guest who set it) become guests, so
// nobody who hosted without that PIN keeps the host's powers; h.mu is held.
func (h *Hub) setPIN(ctx context.Context, pin, keep string) error {
	value := ""
	if pin != "" {
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		value = hex.EncodeToString(salt) + ":" + hex.EncodeToString(hashPIN(pin, salt))
	}
	if err := h.store.SetSetting(ctx, settingPIN, value); err != nil {
		return err
	}
	h.pin = value
	clear(h.guesses)
	h.room.settings.HostPinEnabled = value != ""
	for i, g := range h.room.guests {
		if value != "" && g.DeviceRole == RoleHost && g.ID != keep {
			h.room.guests[i].DeviceRole = RoleGuest
		}
	}
	return nil
}
