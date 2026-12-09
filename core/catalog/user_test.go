package catalog

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

func TestUser(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	own := lyrics.Record{
		ID: "42", TrackName: "Paper Moons", ArtistName: "Invented Band", Album: "Tin Sky", DurationMs: 200000,
		Synced: "[00:10.00]Tin roofs hum", Language: "EN", Lines: 1,
	}
	africa := lyrics.Record{ID: "7", TrackName: "Africa", ArtistName: "Toto", DurationMs: 296000, Synced: "[00:31.62]Paper lanterns drift", Words: &lyrics.Lyrics{}}
	c := New(db, nil, nil, func() string { return "" }, nil)
	c.online = &fakeOnline{audio: writeAudio(t), found: map[string][]sources.Candidate{
		"Invented Band - Paper Moons": {{ID: "HHHHHHHHHHH", Title: "Paper Moons", Channel: "Invented Band - Topic", DurationMs: 200300}},
	}}
	live := lyrics.Record{ID: "43", TrackName: "Paper Lanterns (Live)", ArtistName: "Invented Band", DurationMs: 260000, Synced: "[00:10.00]Tin roofs hum"}
	records := &fakeRecords{records: map[string]lyrics.Record{"42": own, "7": africa, "43": live}, found: []lyrics.Record{own, africa}}
	c.lrclib = records
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if packs, err := c.Packs(); err != nil || slices.ContainsFunc(packs, func(p Pack) bool { return p.ID == minePack }) {
		t.Errorf("Packs before any user entry = %+v, %v; want no pack mine", packs, err)
	}
	if _, err := c.EnqueuePack(ctx, minePack); !errors.Is(err, ErrNotFound) {
		t.Errorf("EnqueuePack(mine) before any user entry = %v, want ErrNotFound", err)
	}
	if _, _, err := c.AddUser(ctx, "42"); !errors.Is(err, ErrNoLibrary) {
		t.Errorf("AddUser without a music folder = %v, want ErrNoLibrary", err)
	}
	c.Library = func() string { return dir }

	more, err := c.More(ctx, "paper", 20)
	want := []More{
		{LrclibID: "42", Title: "Paper Moons", Artist: "Invented Band", Album: "Tin Sky", DurationMs: 200000},
		{LrclibID: "7", Title: "Africa", Artist: "Toto", DurationMs: 296000, HasWordSync: true, CatalogID: "toto-africa"},
	}
	if err != nil || !reflect.DeepEqual(more, want) {
		t.Errorf("More = %+v, %v; want %+v", more, err, want)
	}
	if _, _, err := c.AddUser(ctx, "999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddUser(unknown record) = %v, want ErrNotFound", err)
	}
	e, created, err := c.AddUser(ctx, "42")
	if err != nil || !created || e.ID != "invented-band-paper-moons" || !e.User || !slices.Equal(e.Packs, []string{minePack}) ||
		e.Language != "en" || e.Duet || e.Genres == nil || e.Status != StatusQueued {
		t.Fatalf("AddUser = %+v, %v, %v; want a new user entry, queued", e, created, err)
	}
	if again, created, err := c.AddUser(ctx, "42"); err != nil || created || again.ID != e.ID {
		t.Errorf("AddUser again = %+v, %v, %v; want the entry as it is", again, created, err)
	}
	if pack, created, err := c.AddUser(ctx, "7"); err != nil || created || pack.ID != "toto-africa" || pack.User {
		t.Errorf("AddUser(a pack song) = %+v, %v, %v; want its pack entry", pack, created, err)
	}
	if jobs, err := c.EnqueuePack(ctx, minePack); err != nil || len(jobs) != 0 {
		t.Errorf("EnqueuePack(mine) = %+v, %v; want nothing more to queue", jobs, err)
	}
	packs, err := c.Packs()
	if mine := (Pack{ID: minePack, Title: "My songs", Description: "Songs you added from LRCLIB.", Count: 1}); err != nil || packs[len(packs)-1] != mine {
		t.Errorf("Packs = %+v, %v; want %+v last", packs, err, mine)
	}

	if err := c.Load(ctx); err != nil { // as at the next start
		t.Fatal(err)
	}
	if mine := entries(t, c, Query{Pack: minePack}); len(mine) != 1 || !mine[e.ID].User {
		t.Errorf("pack mine after Load = %+v, want the user entry", mine)
	}
	if more, err := c.More(ctx, "paper", 20); err != nil || more[0].CatalogID != e.ID {
		t.Errorf("More = %+v, %v; want the added song to name its entry", more, err)
	}

	// Its fetch takes the record the user picked, which LRCLIB's search for the song does not find.
	j, ok, err := index.NextJob(ctx, db, index.JobDownload)
	if !ok || err != nil || j.CatalogID != e.ID {
		t.Fatalf("NextJob = %+v, %v, %v", j, ok, err)
	}
	c.fetch(ctx, j, dir)
	e = entries(t, c, Query{Pack: minePack})[e.ID]
	if e.Status != StatusInLibrary {
		t.Fatalf("user entry after its fetch = %+v, want in the library", e)
	}
	if m := manifest(t, db, e.SongID); m.Source.Lyrics == nil || m.Source.Lyrics.ID != "42" || m.Album != "Tin Sky" ||
		m.Source.Reference != sources.WatchURL("HHHHHHHHHHH") {
		t.Errorf("saved %+v, want the picked record's lyrics", m)
	}

	// A live recording the user picks is not the studio one they saved.
	putSaved(t, db, "Paper Lanterns", "Invented Band", "JJJJJJJJJJJ")
	if e, created, err := c.AddUser(ctx, "43"); err != nil || !created || e.Status != StatusQueued || e.SongID != "" || e.Title != "Paper Lanterns (Live)" {
		t.Errorf("AddUser(a live record) = %+v, %v, %v; want queued, not linked to the studio save", e, created, err)
	}

	// Free-text records are often titled as videos are: their song is the entry it already is.
	video := lyrics.Record{ID: "44", TrackName: "invented BAND - Paper Moons (Official Video)", ArtistName: "Invented Band", DurationMs: 200000, Synced: "[00:10.00]Tin roofs hum"}
	records.records["44"], records.found = video, []lyrics.Record{video}
	if more, err := c.More(ctx, "paper moons", 20); err != nil || len(more) != 1 || more[0].Title != "Paper Moons" || more[0].CatalogID != e.ID {
		t.Errorf("More = %+v, %v; want Paper Moons, in the catalog as %s", more, err, e.ID)
	}
	if again, created, err := c.AddUser(ctx, "44"); err != nil || created || again.ID != e.ID {
		t.Errorf("AddUser(a record titled as a video) = %+v, %v, %v; want entry %s as it is", again, created, err, e.ID)
	}
	// A pack song whose own title holds brackets is the entry it is, brackets and all.
	const subtitled = "Glass Rivers (Slow Light)"
	packID := slug("Invented Band", subtitled)
	if _, err := db.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry) VALUES (?, ?, 'Invented Band', '{"genres":[],"packs":["80s"]}')`,
		packID, subtitled); err != nil {
		t.Fatal(err)
	}
	pack := lyrics.Record{ID: "45", TrackName: subtitled, ArtistName: "Invented Band", DurationMs: 210000, Synced: "[00:10.00]Tin roofs hum"}
	records.records["45"], records.found = pack, []lyrics.Record{pack}
	if more, err := c.More(ctx, "glass rivers", 20); err != nil || len(more) != 1 || more[0].Title != subtitled || more[0].CatalogID != packID {
		t.Errorf("More = %+v, %v; want %s, in the catalog as %s", more, err, subtitled, packID)
	}
	if again, created, err := c.AddUser(ctx, "45"); err != nil || created || again.ID != packID || again.User {
		t.Errorf("AddUser(a pack song titled with brackets) = %+v, %v, %v; want its pack entry", again, created, err)
	}
	for track, want := range map[string]string{
		"Paper Moons - Remastered 2011":        "Paper Moons - Remastered 2011", // not the artist
		"Paper Moons [Lyrics] | Tin Sky":       "Paper Moons",
		"Invented Band - Paper Moons (Live)":   "Paper Moons (Live)",
		"[Lyrics] Invented Band - Paper Moons": "Paper Moons",
	} {
		if _, got := recordTitle(lyrics.Record{TrackName: track, ArtistName: "Invented Band"}); got != want {
			t.Errorf("recordTitle(%q) = %q, want %q", track, got, want)
		}
	}
}
