package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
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

func TestUserPacks(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	c := New(db, nil, nil, t.TempDir, nil)
	c.online, c.lrclib = &fakeOnline{}, &fakeRecords{}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.CreatePack(ctx, "Party")
	if err != nil || !strings.HasPrefix(p.ID, "pack-") || p.Title != "Party" || !p.User {
		t.Fatalf("CreatePack = %+v, %v", p, err)
	}
	if _, err := c.CreatePack(ctx, "PARTY"); !errors.Is(err, ErrExists) {
		t.Errorf("CreatePack(a title taken) = %v, want ErrExists", err)
	}
	if packs, err := c.Packs(); err != nil || packs[len(packs)-1] != p {
		t.Errorf("Packs = %+v, %v; want %+v last", packs, err, p)
	}
	if jobs, err := c.EnqueuePack(ctx, p.ID); err != nil || len(jobs) != 0 {
		t.Errorf("EnqueuePack(an empty pack) = %+v, %v; want no jobs", jobs, err)
	}

	const song = "queen-bohemian-rhapsody"
	for _, pair := range [][2]string{{"nope", song}, {p.ID, "nope"}, {"classics", song}, {minePack, song}} {
		if err := c.AddToPack(ctx, pair[0], pair[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("AddToPack(%s, %s) = %v, want ErrNotFound", pair[0], pair[1], err)
		}
	}
	for range 2 {
		if err := c.AddToPack(ctx, p.ID, song); err != nil {
			t.Fatal(err)
		}
	}
	// A song dropped from every curated pack stays while a pack the user made has it.
	if _, err := db.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry) VALUES ('gone-song', 'x', 'y', json_object('genres', json('[]'), 'packs', json_array('old', ?)))`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.Load(ctx); err != nil { // as at the next start
		t.Fatal(err)
	}
	in := entries(t, c, Query{Pack: p.ID})
	if len(in) != 2 || !slices.Equal(in[song].Packs, []string{"classics", p.ID}) || !slices.Equal(in["gone-song"].Packs, []string{p.ID}) {
		t.Errorf("pack after Load = %+v, want Bohemian Rhapsody and the dropped song", in)
	}
	if jobs, err := c.EnqueuePack(ctx, p.ID); err != nil || len(jobs) != 2 {
		t.Errorf("EnqueuePack = %+v, %v; want both songs queued", jobs, err)
	}

	if err := c.RemoveFromPack(ctx, p.ID, song); err != nil {
		t.Fatal(err)
	}
	if e := entries(t, c, Query{Q: "bohemian"})[song]; !slices.Equal(e.Packs, []string{"classics"}) {
		t.Errorf("removed song = %+v, want in its curated pack only", e)
	}
	if err := c.DeletePack(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.DeletePack(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeletePack again = %v, want ErrNotFound", err)
	}
	if packs, err := c.Packs(); err != nil || slices.ContainsFunc(packs, func(q Pack) bool { return q.User }) {
		t.Errorf("Packs after DeletePack = %+v, %v", packs, err)
	}
	// Its song in no other pack and not in the library leaves the catalog, its fetch cancelled.
	all := entries(t, c, Query{Limit: 500})
	if _, ok := all["gone-song"]; ok {
		t.Error("the song only a deleted pack had stayed in the catalog")
	}
	if _, active, err := index.ActiveJob(ctx, db, index.JobDownload, "", "gone-song"); err != nil || active {
		t.Errorf("its download is active = %v, %v; want cancelled", active, err)
	}
	if e := all[song]; !slices.Equal(e.Packs, []string{"classics"}) {
		t.Errorf("Bohemian Rhapsody after DeletePack = %+v, want in its curated pack", e)
	}
}

func TestRenamePack(t *testing.T) {
	ctx := t.Context()
	c := New(openDB(t), nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.CreatePack(ctx, "Party")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreatePack(ctx, "Other"); err != nil {
		t.Fatal(err)
	}
	if err := c.AddToPack(ctx, p.ID, "queen-bohemian-rhapsody"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.RenamePack(ctx, p.ID, "PARTY time"); err != nil || got.ID != p.ID || got.Title != "PARTY time" || got.Count != 1 || !got.User {
		t.Errorf("RenamePack = %+v, %v", got, err)
	}
	if _, err := c.RenamePack(ctx, p.ID, "party TIME"); err != nil {
		t.Errorf("RenamePack(its own title, recased) = %v", err)
	}
	if _, err := c.RenamePack(ctx, p.ID, "other"); !errors.Is(err, ErrExists) {
		t.Errorf("RenamePack(another pack's title) = %v, want ErrExists", err)
	}
	for _, id := range []string{"classics", minePack, "nope"} {
		if _, err := c.RenamePack(ctx, id, "New"); !errors.Is(err, ErrNotFound) {
			t.Errorf("RenamePack(%s) = %v, want ErrNotFound", id, err)
		}
	}
	for title, want := range map[string]bool{"  ": false, " Fine ": true, strings.Repeat("é", 60): true, strings.Repeat("é", 61): false} {
		if _, ok := PackTitle(title); ok != want {
			t.Errorf("PackTitle(%q) = %v, want %v", title, ok, want)
		}
	}
}

// Removing a song from My songs: one in no other pack and not in the library leaves the catalog;
// one in the library, or in another pack, stays.
func TestRemoveFromMine(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	c := New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.CreatePack(ctx, "Party")
	if err != nil {
		t.Fatal(err)
	}
	saved := putSaved(t, db, "Saved Song", "Someone", "SSSSSSSSSSS")
	for _, e := range []struct{ id, packs, song string }{
		{"only-mine", `["mine"]`, ""}, {"saved-mine", `["mine"]`, saved}, {"two-packs", `["mine","` + p.ID + `"]`, ""},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry, song_id, user) VALUES (?1, ?1, 'x', json_object('genres', json('[]'), 'packs', json(?2), 'lrclibId', '42'), ?3, 1);
			INSERT INTO catalog_fts (id, title, artist) VALUES (?1, ?1, 'x')`, e.id, e.packs, e.song); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := index.AddJob(ctx, db, index.Job{Type: index.JobDownload, CatalogID: "only-mine"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"only-mine", "saved-mine", "two-packs"} {
		if err := c.RemoveFromPack(ctx, minePack, id); err != nil {
			t.Fatalf("RemoveFromPack(mine, %s) = %v", id, err)
		}
	}
	if err := c.RemoveFromPack(ctx, minePack, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveFromPack(mine, unknown) = %v, want ErrNotFound", err)
	}
	if err := c.AddToPack(ctx, minePack, "two-packs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddToPack(mine) = %v, want ErrNotFound: only LRCLIB songs join it", err)
	}
	check := func(when string) {
		all := entries(t, c, Query{Limit: 500})
		if _, ok := all["only-mine"]; ok {
			t.Errorf("%s: a song only My songs had stayed in the catalog", when)
		}
		if e, ok := all["saved-mine"]; !ok || len(e.Packs) != 0 || e.SongID != saved {
			t.Errorf("%s: a song in the library = %+v, %v; want kept, linked, in no pack", when, e, ok)
		}
		if e := all["two-packs"]; !slices.Equal(e.Packs, []string{p.ID}) {
			t.Errorf("%s: a song in another pack = %+v, want in that pack", when, e)
		}
	}
	check("after removing")
	if _, active, err := index.ActiveJob(ctx, db, index.JobDownload, "", "only-mine"); err != nil || active {
		t.Errorf("only-mine's download is active = %v, %v; want cancelled", active, err)
	}
	var fts int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM catalog_fts WHERE id = 'only-mine'`).Scan(&fts); err != nil || fts != 0 {
		t.Errorf("only-mine search rows = %d, %v; want none", fts, err)
	}
	if err := c.Load(ctx); err != nil { // as at the next start
		t.Fatal(err)
	}
	check("after Load")
}

func TestImportExport(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	c := New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	count := func() (packs, rows int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM user_packs), (SELECT COUNT(*) FROM catalog)`).Scan(&packs, &rows); err != nil {
			t.Fatal(err)
		}
		return packs, rows
	}

	// A curated pack file imports as it is; its songs keep their entries.
	duets, err := packFiles.ReadFile("packs/2-duets.json")
	if err != nil {
		t.Fatal(err)
	}
	_, rows := count()
	p, err := c.ImportPack(ctx, duets)
	if err != nil || p.Title != "Duets" || p.Count != 25 || !p.User {
		t.Fatalf("ImportPack(duets) = %+v, %v", p, err)
	}
	if in := entries(t, c, Query{Pack: p.ID}); len(in) != 25 || !slices.Equal(in["lady-gaga-bradley-cooper-shallow"].Packs, []string{"duets", "2010s", p.ID}) {
		t.Errorf("imported duets = %d entries, Shallow %+v", len(in), in["lady-gaga-bradley-cooper-shallow"])
	}
	if _, after := count(); after != rows {
		t.Errorf("catalog rows %d → %d, want no new entry", rows, after)
	}
	if _, err := c.ImportPack(ctx, duets); !errors.Is(err, ErrExists) {
		t.Errorf("ImportPack(duets) again = %v, want ErrExists", err)
	}

	// New songs become entries with the file's facts; songs the catalog has keep theirs.
	mixed := `{"title": " Mixed ", "songs": [
		{"title": "Bohemian Rhapsody", "artist": "Queen", "year": 1999, "genres": ["Polka"], "duet": false},
		{"title": " Paper Moons ", "artist": "Invented Band", "genres": [], "duet": true}]}`
	p, err = c.ImportPack(ctx, []byte(mixed))
	if err != nil || p.Title != "Mixed" || p.Count != 2 {
		t.Fatalf("ImportPack(mixed) = %+v, %v", p, err)
	}
	in := entries(t, c, Query{Pack: p.ID})
	if e := in["invented-band-paper-moons"]; e.Title != "Paper Moons" || !e.Duet || e.Status != StatusNew || e.User || e.Genres == nil {
		t.Errorf("new song = %+v, want a new entry with the file's facts", e)
	}
	if e := in["queen-bohemian-rhapsody"]; e.Year != 1975 || !slices.Equal(e.Genres, []string{"Rock"}) {
		t.Errorf("Bohemian Rhapsody = %+v, want its own facts", e)
	}
	if found, err := c.Search(ctx, Query{Q: "paper moons"}); err != nil || len(found) != 1 {
		t.Errorf("Search(paper moons) = %+v, %v; want the new song", found, err)
	}
	if err := c.Load(ctx); err != nil { // as at the next start
		t.Fatal(err)
	}
	if in := entries(t, c, Query{Pack: p.ID}); len(in) != 2 {
		t.Errorf("Mixed after Load = %+v, want both songs", in)
	}

	// Its export reads back: the same songs, by artist and title.
	doc, err := c.ExportPack(ctx, p.ID)
	want := PackFile{ID: "mixed", Title: "Mixed", Description: userPackDescription, Songs: []packSong{
		{Title: "Paper Moons", Artist: "Invented Band", Genres: []string{}, Duet: true},
		{Title: "Bohemian Rhapsody", Artist: "Queen", Year: 1975, Genres: []string{"Rock"}, Language: "en"},
	}}
	if err != nil || !reflect.DeepEqual(doc, want) {
		t.Fatalf("ExportPack = %+v, %v; want %+v", doc, err, want)
	}
	file, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeletePack(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := c.ImportPack(ctx, file); err != nil || again.Count != 2 {
		t.Errorf("ImportPack(its export) = %+v, %v", again, err)
	}
	for _, id := range []string{"classics", "nope"} {
		if _, err := c.ExportPack(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("ExportPack(%s) = %v, want ErrNotFound", id, err)
		}
	}

	// A bad file imports nothing, and says why.
	song := `{"title": "Glass Rivers", "artist": "Invented Band", "genres": [], "duet": false}`
	pack := func(songs ...string) string { return `{"title": "Bad", "songs": [` + strings.Join(songs, ",") + `]}` }
	many := make([]string, maxPackSongs+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"title": "Song %d", "artist": "A", "genres": [], "duet": false}`, i)
	}
	packs, rows := count()
	for file, why := range map[string]string{
		`not json`:                                "not a pack",
		`{"title": "Bad", "songs": [], "x": 1}`:   `unknown field "x"`,
		pack(song) + pack(song):                   "more than one pack",
		`{"title": " ", "songs": [` + song + `]}`: "1 to 60 characters",
		pack():        "no songs",
		pack(many...): "at most 1000",
		pack(song, `{"title": "", "artist": "A", "genres": [], "duet": false}`):              "Song 2",
		pack(`{"title": "!!", "artist": "?", "genres": [], "duet": false}`):                  "a letter or a digit",
		pack(`{"title": "T", "artist": "A", "year": 1850, "genres": [], "duet": false}`):     "year must be from 1900",
		pack(`{"title": "T", "artist": "A", "language": "EN", "genres": [], "duet": false}`): "two-letter code",
		pack(`{"title": "T", "artist": "A", "genres": [" "], "duet": false}`):                "up to 10 genres",
		pack(song, song): "in the pack twice",
	} {
		_, err := c.ImportPack(ctx, []byte(file))
		var bad BadPack
		if !errors.As(err, &bad) || !strings.Contains(string(bad), why) {
			t.Errorf("ImportPack(%.60s) = %v, want a BadPack saying %q", file, err, why)
		}
	}
	if p, r := count(); p != packs || r != rows {
		t.Errorf("bad files left %d packs and %d entries, want %d and %d", p, r, packs, rows)
	}
}
