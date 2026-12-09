package lyrics

import (
	"cmp"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSynced(t *testing.T) {
	answers := map[string]string{
		// A live version first, a karaoke re-recording, then the album version on three
		// compilations, one a second off and timed late.
		"Glow": `[{"duration":499,"syncedLyrics":"[00:03.85]la live","albumName":"Live Somewhere"},
			{"duration":296,"syncedLyrics":"[00:34.00]la dee","albumName":"Karaoke Hits"},
			{"duration":215,"instrumental":true},
			{"duration":295.9,"syncedLyrics":"[00:31.60]la dee","albumName":"First Album"},
			{"duration":296,"syncedLyrics":"[00:31.60]la dee","albumName":"null"},
			{"duration":295,"syncedLyrics":"[00:33.00]la dee","albumName":"Hits"},
			{"duration":300,"plainLyrics":"plain only"}]`,
		"Plain": `[{"duration":200,"plainLyrics":"no stamps"}]`,
		// The artist's other songs named after it outnumber it, and come first.
		"Bright": `[{"trackName":"Bright Duet (with Someone)","duration":259,"syncedLyrics":"[00:01.00]duet"},
			{"trackName":"Bright Symphony","duration":260,"syncedLyrics":"[00:01.00]symphony"},
			{"trackName":"bright","duration":263,"syncedLyrics":"[00:02.00]original"},
			{"trackName":"Bright","duration":263,"syncedLyrics":"[00:02.00]original"}]`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search" || r.UserAgent() == "" {
			t.Errorf("request %s, User-Agent %q", r.URL, r.UserAgent())
		}
		_, _ = w.Write([]byte(cmp.Or(answers[r.URL.Query().Get("track_name")], "[]")))
	}))
	defer srv.Close()
	c := NewLRCLIB("test")
	c.BaseURL = srv.URL
	got, err := c.Synced(t.Context(), "Glow", "The Band")
	if err != nil || got != (Track{SyncedLyrics: "[00:31.60]la dee", DurationMs: 295900, Album: "First Album"}) {
		t.Errorf("Synced = %+v, %v; want the version most results share, timed as most are", got, err)
	}
	if got, err := c.Synced(t.Context(), "Bright", "The Band"); err != nil || got.SyncedLyrics != "[00:02.00]original" || got.DurationMs != 263000 {
		t.Errorf("Synced(Bright) = %+v, %v; want the song of that very title", got, err)
	}
	for _, title := range []string{"Plain", "Missing"} {
		if _, err := c.Synced(t.Context(), title, "The Band"); !errors.Is(err, ErrNoSyncedLyrics) {
			t.Errorf("Synced(%s) = %v, want ErrNoSyncedLyrics", title, err)
		}
	}
}
