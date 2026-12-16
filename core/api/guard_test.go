package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/encore-karaoke/encore/core/party"
)

func TestHostPIN(t *testing.T) {
	db := testDB(t)
	h := New(Options{Songs: db})
	host := decode[party.Session](t, send(t, h, "POST", "/api/v1/rooms", ""))
	if host.HostToken == nil || host.HostToken.Token == "" {
		t.Fatalf("host session without a host token: %+v", host)
	}
	settings := "/api/v1/rooms/" + host.Room.ID + "/settings"
	asHost := "Authorization: Bearer " + host.GuestToken

	// PIN off: anyone hosts and anyone changes the library, as before.
	if rec := send(t, h, "POST", "/api/v1/jobs/retry-failed", ""); rec.Code == http.StatusForbidden {
		t.Errorf("PIN off, retry-failed with no token = %d", rec.Code)
	}
	if rec := send(t, h, "PATCH", settings, `{"hostPinEnabled":true,"hostPin":"48"}`, asHost); rec.Code != http.StatusBadRequest {
		t.Errorf("a 2-digit PIN = %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, h, "PATCH", settings, `{"hostPinEnabled":true,"hostPin":"4821"}`, asHost); rec.Code != http.StatusOK ||
		!decode[party.Settings](t, rec).HostPinEnabled {
		t.Fatalf("turn the PIN on = %d %s", rec.Code, rec.Body)
	}
	if info := decode[SystemInfo](t, get(t, h, "/api/v1/system/info")); !info.Capabilities.HostPinEnabled || info.Capabilities.GuestDownloadsAllowed {
		t.Errorf("capabilities with the PIN on = %+v", info.Capabilities)
	}

	// Hosting needs the PIN's token now; the one from before the PIN is no good.
	if rec := send(t, h, "POST", "/api/v1/rooms", ""); rec.Code != http.StatusForbidden {
		t.Errorf("POST /rooms with no token = %d", rec.Code)
	}
	if rec := send(t, h, "POST", "/api/v1/rooms", "", "Authorization: Bearer "+host.HostToken.Token); rec.Code != http.StatusForbidden {
		t.Errorf("POST /rooms with a token from before the PIN = %d", rec.Code)
	}
	if rec := send(t, h, "POST", "/api/v1/auth/host-pin", `{"pin":"0000"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not the host PIN") {
		t.Errorf("a wrong PIN = %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, h, "POST", "/api/v1/auth/host-pin", `{"pin":"12345"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a 5-digit PIN = %d", rec.Code)
	}
	rec := send(t, h, "POST", "/api/v1/auth/host-pin", `{"pin":"4821"}`)
	tok := decode[party.AuthToken](t, rec)
	if rec.Code != http.StatusOK || tok.Token == "" || time.Until(tok.ExpiresAt) < 23*time.Hour {
		t.Fatalf("the right PIN = %d %s", rec.Code, rec.Body)
	}
	withToken := "Authorization: Bearer " + tok.Token
	renewed := decode[party.AuthToken](t, send(t, h, "POST", "/api/v1/auth/host-pin", `{}`, withToken))
	if renewed.Token == "" {
		t.Error("a current token didn't renew")
	}
	rec = send(t, h, "POST", "/api/v1/rooms", `{"nickname":"Ada","avatar":{"emoji":"🦊","color":"#fa8746"}}`, withToken)
	phone := decode[party.Session](t, rec)
	if rec.Code != http.StatusOK || phone.Room.ID != host.Room.ID || phone.HostToken == nil {
		t.Errorf("a phone hosts with the token = %d %s", rec.Code, rec.Body)
	}
	cleo := decode[party.Session](t, send(t, h, "POST", "/api/v1/rooms/"+host.Room.ID+"/join", `{"nickname":"Cleo","avatar":{"emoji":"🐳","color":"#4f9dff"}}`))
	rec = send(t, h, "POST", "/api/v1/rooms", `{"nickname":"Cleo","avatar":{"emoji":"🐳","color":"#4f9dff"},"guestToken":"`+cleo.GuestToken+`"}`, withToken)
	if again := decode[party.Session](t, rec); rec.Code != http.StatusOK || again.GuestID != cleo.GuestID || again.GuestToken != cleo.GuestToken {
		t.Errorf("a guest hosts with their guest token = %d %s: want the same guest", rec.Code, rec.Body)
	}

	// Routes that change the library or the server want the token; the room's own check their callers.
	for _, route := range []struct{ method, path, body string }{
		{"DELETE", "/api/v1/songs/01JF8Z5Q4N2V7XK3M9T6R8W0YD", ""},
		{"PATCH", "/api/v1/songs/01JF8Z5Q4N2V7XK3M9T6R8W0YD/offset", `{"lyricOffsetMs":100}`},
		{"PUT", "/api/v1/songs/01JF8Z5Q4N2V7XK3M9T6R8W0YD/lyrics", `{"lrc":""}`},
		{"POST", "/api/v1/downloads", `{"url":"https://youtu.be/dQw4w9WgXcQ"}`},
		{"POST", "/api/v1/catalog/packs", `{"title":"Mine"}`},
		{"POST", "/api/v1/catalog/42/fetch", `{}`},
		{"POST", "/api/v1/jobs/retry-failed", ""},
		{"POST", "/api/v1/jobs/x/cancel", ""},
	} {
		if rec := send(t, h, route.method, route.path, route.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with no token = %d", route.method, route.path, rec.Code)
		}
		if rec := send(t, h, route.method, route.path, route.body, "Authorization: Bearer "+host.HostToken.Token); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a token from before the PIN = %d", route.method, route.path, rec.Code)
		}
		if rec := send(t, h, route.method, route.path, route.body, withToken); rec.Code == http.StatusForbidden {
			t.Errorf("%s %s with the host token = %d %s", route.method, route.path, rec.Code, rec.Body)
		}
	}
	ada := decode[party.Session](t, send(t, h, "POST", "/api/v1/rooms/"+host.Room.ID+"/join", `{"nickname":"Ben","avatar":{"emoji":"🐙","color":"#68cbfb"}}`))
	if ada.GuestToken == "" {
		t.Error("a guest can't join under the PIN")
	}
	if rec := send(t, h, "PATCH", settings, `{"allowGuestDownloads":true}`, "Authorization: Bearer "+ada.GuestToken); rec.Code != http.StatusForbidden {
		t.Errorf("a guest's PATCH settings = %d", rec.Code)
	}
	if rec := send(t, h, "PATCH", settings, `{"allowGuestDownloads":true}`, asHost); rec.Code != http.StatusOK {
		t.Fatalf("allow guest downloads = %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, h, "POST", "/api/v1/downloads", `{"url":"https://youtu.be/dQw4w9WgXcQ"}`); rec.Code == http.StatusForbidden {
		t.Errorf("a guest's Save Offline when the room allows it = %d", rec.Code)
	}
	if rec := send(t, h, "POST", "/api/v1/jobs/retry-failed", ""); rec.Code != http.StatusForbidden {
		t.Errorf("guest downloads opened another route: %d", rec.Code)
	}

	// Wrong guesses lock the address out, with the wait in Retry-After.
	for range 5 {
		rec = send(t, h, "POST", "/api/v1/auth/host-pin", `{"pin":"0000"}`)
	}
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "300" || !strings.Contains(rec.Body.String(), "5 minutes") {
		t.Errorf("the fifth wrong PIN = %d %s (Retry-After %q)", rec.Code, rec.Body, rec.Header().Get("Retry-After"))
	}
	if rec := send(t, h, "POST", "/api/v1/auth/host-pin", `{"pin":"4821"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the right PIN while locked out = %d", rec.Code)
	}

	// The PIN and the key that signs tokens are in the index: a restarted server takes the token.
	restarted := New(Options{Songs: db})
	if rec := send(t, restarted, "POST", "/api/v1/rooms", "", "Authorization: Bearer "+renewed.Token); rec.Code != http.StatusCreated {
		t.Errorf("host after a restart with the token = %d %s", rec.Code, rec.Body)
	}
	if rec := send(t, restarted, "POST", "/api/v1/rooms", ""); rec.Code != http.StatusForbidden {
		t.Errorf("host after a restart with no token = %d", rec.Code)
	}
}

func TestSameSite(t *testing.T) {
	h := New(Options{Songs: testDB(t), TrustedOrigins: []string{"mygo://localhost"}})
	host := decode[party.Session](t, send(t, h, "POST", "/api/v1/rooms", "", "Origin: http://example.com", "Sec-Fetch-Site: same-origin"))
	if host.GuestToken == "" {
		t.Fatal("no room")
	}
	for _, tc := range []struct {
		name    string
		headers []string
		ok      bool
	}{
		{"no Origin (a native app, curl)", nil, true},
		{"this server's page", []string{"Origin: http://example.com"}, true},
		{"this server's page, fetch metadata", []string{"Origin: http://example.com", "Sec-Fetch-Site: same-origin"}, true},
		{"the desktop app's page", []string{"Origin: mygo://localhost", "Sec-Fetch-Site: cross-site"}, true},
		{"another site", []string{"Origin: http://evil.example"}, false},
		{"another port", []string{"Origin: http://example.com:9999"}, false},
		{"another site, fetch metadata", []string{"Sec-Fetch-Site: cross-site"}, false},
		{"a sibling site", []string{"Origin: http://example.com:9999", "Sec-Fetch-Site: same-site"}, false},
	} {
		rec := send(t, h, "POST", "/api/v1/rooms/"+host.Room.ID+"/join", `{"nickname":"Ada","avatar":{"emoji":"🦊","color":"#fa8746"}}`, tc.headers...)
		if ok := rec.Code == http.StatusOK; ok != tc.ok {
			t.Errorf("POST join from %s = %d %s", tc.name, rec.Code, rec.Body)
		}
		if !tc.ok { // an allowed handshake needs a real connection: see below
			ws := send(t, h, "GET", "/ws/room/"+host.Room.ID, "", append(tc.headers, "Connection: Upgrade", "Upgrade: websocket")...)
			if ws.Code != http.StatusForbidden {
				t.Errorf("socket from %s = %d %s", tc.name, ws.Code, ws.Body)
			}
		}
	}
	if rec := send(t, h, "GET", "/api/v1/rooms/active", "", "Origin: http://evil.example", "Sec-Fetch-Site: cross-site"); rec.Code != http.StatusOK {
		t.Errorf("a read from another site = %d", rec.Code)
	}

	// A real socket from another site's page fails its handshake; one from this server's opens.
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/room/" + host.Room.ID
	if ws, err := websocket.Dial(url, "", "http://evil.example"); err == nil {
		_ = ws.Close()
		t.Error("a socket from another site opened")
	}
	for _, origin := range []string{srv.URL, "mygo://localhost"} {
		ws, err := websocket.Dial(url, "", origin)
		if err != nil {
			t.Fatalf("a socket from %s: %v", origin, err)
		}
		var m struct{ Type string }
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		if err := websocket.JSON.Receive(ws, &m); err != nil || m.Type != "room.snapshot" {
			t.Errorf("first message from %s = %+v, %v", origin, m, err)
		}
		_ = ws.Close()
	}
}
