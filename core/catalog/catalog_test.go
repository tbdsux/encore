package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/ai"
	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

func TestPacks(t *testing.T) {
	packs, err := readPacks()
	if err != nil {
		t.Fatal(err)
	}
	language := regexp.MustCompile(`^[a-z]{2}$`)
	seen := map[string]any{} // a song's facts by entry id, across packs
	var ids []string
	for _, p := range packs {
		ids = append(ids, p.ID)
		if p.Title == "" || p.Description == "" || p.Count < 25 || p.Count > 40 {
			t.Errorf("pack %q: %q, %q, %d songs", p.ID, p.Title, p.Description, p.Count)
		}
		inPack := map[string]bool{}
		for _, s := range p.Songs {
			id := slug(s.Artist, s.Title)
			if inPack[id] {
				t.Errorf("pack %s has %s twice", p.ID, id)
			}
			inPack[id] = true
			if s.Title == "" || s.Artist == "" || len(s.Genres) == 0 || !language.MatchString(s.Language) || s.Year < 1950 || s.Year > 2025 {
				t.Errorf("pack %s: song %+v lacks a title, artist, genre, language or plausible year", p.ID, s)
			}
			if p.ID == "duets" && !s.Duet {
				t.Errorf("duets pack: %s is not a duet", id)
			}
			if first, ok := seen[id]; ok && !reflect.DeepEqual(first, s) {
				t.Errorf("%s differs between packs: %+v and %+v", id, first, s)
			}
			seen[id] = s
		}
	}
	if want := []string{"classics", "duets", "80s", "90s", "2000s", "2010s"}; !slices.Equal(ids, want) {
		t.Errorf("packs = %v, want %v", ids, want)
	}
}

func TestLoad(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	// The user's own file, not an online save: not linked.
	putSong(t, db, "s-africa", "Africa (Remastered 2011)", "TOTO", library.Capabilities{}, nil, false)
	kept := putSaved(t, db, "Old Song", "Someone", "KKKKKKKKKKK")
	// A saved karaoke video, which an earlier link linked as any song of the same name.
	video := filepath.Join(t.TempDir(), "video.mp4")
	if err := os.WriteFile(video, []byte("mp4 video"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := library.SaveBundle(ctx, t.TempDir(), "Africa", library.NewSong{
		Title: "Africa", Artist: "Toto", DurationMs: 1000, Source: sources.WatchURL("VVVVVVVVVVV"), Audio: writeAudio(t), Video: video, BurnedLyrics: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	karaoke, err := library.IndexBundle(ctx, db, path)
	if err != nil {
		t.Fatal(err)
	}
	for id, songID := range map[string]string{"gone-song": "", "kept-song": kept, "gone-link": "s-gone", "own-file": "s-africa", "karaoke-video": karaoke} {
		if _, err := db.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry, song_id) VALUES (?, 'x', 'y', '{"genres":[],"duet":false,"packs":["old"]}', ?)`, id, songID); err != nil {
			t.Fatal(err)
		}
	}
	// User entries: one a pack dropped since (its packs reset to mine), one a pack now has.
	if _, err := db.ExecContext(ctx, `INSERT INTO catalog (id, title, artist, entry, user) VALUES
		('mine-song', 'x', 'y', '{"genres":[],"duet":false,"packs":["old","mine"],"lrclibId":"42"}', 1),
		('abba-dancing-queen', 'Dancing Queen', 'ABBA', '{"genres":[],"duet":false,"packs":["mine"],"lrclibId":"43"}', 1)`); err != nil {
		t.Fatal(err)
	}
	c := New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE catalog SET unavailable = 1, error = 'nope' WHERE id = 'queen-bohemian-rhapsody'`); err != nil {
		t.Fatal(err)
	}
	if err := c.Load(ctx); err != nil {
		t.Fatalf("loading again: %v", err)
	}

	packs, _ := readPacks()
	distinct := map[string]bool{"kept-song": true, "mine-song": true}
	for _, p := range packs {
		for _, s := range p.Songs {
			distinct[slug(s.Artist, s.Title)] = true
		}
	}
	var rows, fts int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM catalog), (SELECT COUNT(*) FROM catalog_fts)`).Scan(&rows, &fts); err != nil {
		t.Fatal(err)
	}
	if rows != len(distinct) || fts != rows {
		t.Errorf("catalog holds %d entries and %d search rows, want %d", rows, fts, len(distinct))
	}
	all := entries(t, c, Query{Limit: 500})
	if e := all["toto-africa"]; e.SongID != "" || e.Status != StatusNew {
		t.Errorf("Africa = %+v, want not linked to the user's remaster", e)
	}
	if e := all["queen-bohemian-rhapsody"]; e.Status != StatusUnavailable || e.Error != "nope" {
		t.Errorf("Bohemian Rhapsody = %+v, want its last fetch's outcome kept", e)
	}
	if e := all["lady-gaga-bradley-cooper-shallow"]; !slices.Equal(e.Packs, []string{"duets", "2010s"}) || !e.Duet || e.Decade != "2010s" {
		t.Errorf("Shallow = %+v, want in both its packs", e)
	}
	if e, ok := all["kept-song"]; !ok || len(e.Packs) != 0 || e.Packs == nil {
		t.Errorf("an entry the library has = %+v, %v; want kept, in no pack", e, ok)
	}
	for _, id := range []string{"gone-song", "gone-link", "own-file", "karaoke-video"} {
		if _, ok := all[id]; ok {
			t.Errorf("%s, dropped from every pack and not linked to an online save, was kept", id)
		}
	}
	if e, ok := all["mine-song"]; !ok || !e.User || !slices.Equal(e.Packs, []string{minePack}) {
		t.Errorf("a user entry = %+v, %v; want kept in pack mine", e, ok)
	}
	var picked string
	if err := db.QueryRowContext(ctx, `SELECT json_extract(entry, '$.lrclibId') FROM catalog WHERE id = 'abba-dancing-queen'`).Scan(&picked); err != nil {
		t.Fatal(err)
	}
	if e := all["abba-dancing-queen"]; !e.User || !slices.Equal(e.Packs, []string{"classics", minePack}) || picked != "43" {
		t.Errorf("a user entry a pack has = %+v with record %q, want in its pack and mine, with the record picked", e, picked)
	}

	if found, err := c.Search(ctx, Query{Q: "rhaps bohem"}); err != nil || len(found) == 0 || found[0].ID != "queen-bohemian-rhapsody" {
		t.Errorf("Search(rhaps bohem) = %+v, %v", found, err)
	}
	duets, err := c.Search(ctx, Query{Pack: "duets", Duet: true})
	if err != nil || len(duets) != packs[1].Count {
		t.Errorf("duets pack = %d entries, %v; want %d", len(duets), err, packs[1].Count)
	}
	rock, err := c.Search(ctx, Query{Genre: "ROCK", Decade: "1980s", Limit: 3})
	if err != nil || len(rock) != 3 {
		t.Fatalf("rock of the 1980s = %+v, %v; want 3", rock, err)
	}
	for _, e := range rock {
		if e.Decade != "1980s" || !slices.Contains(e.Genres, "Rock") {
			t.Errorf("rock of the 1980s found %+v", e)
		}
	}
}

func TestStatus(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	c := New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// claim queues a job and, unless it stays queued, runs it and maybe finishes it.
	claim := func(j index.Job, finish, errMsg string) {
		t.Helper()
		_, err := index.AddJob(ctx, db, j)
		must(err)
		if finish == index.JobQueued {
			return
		}
		running, ok, err := index.NextJob(ctx, db, j.Type)
		if !ok || err != nil {
			t.Fatalf("NextJob = %v, %v", ok, err)
		}
		if finish != index.JobRunning {
			must(index.FinishJob(ctx, db, running.ID, finish, errMsg, ""))
		}
	}
	claim(index.Job{Type: index.JobDownload, CatalogID: "abba-dancing-queen"}, index.JobFailed, "Could not reach LRCLIB for the lyrics.")
	claim(index.Job{Type: index.JobDownload, CatalogID: "toto-africa"}, index.JobRunning, "")
	claim(index.Job{Type: index.JobDownload, CatalogID: "journey-dont-stop-believin"}, index.JobQueued, "")
	// cancel queues a job and cancels it.
	cancel := func(j index.Job) {
		t.Helper()
		j, err := index.AddJob(ctx, db, j)
		must(err)
		_, err = index.CancelJob(ctx, db, j.ID)
		must(err)
	}
	cancel(index.Job{Type: index.JobDownload, CatalogID: "queen-bohemian-rhapsody"})
	_, err := db.ExecContext(ctx, `UPDATE catalog SET unavailable = 1, error = 'No match.' WHERE id = 'gloria-gaynor-i-will-survive'`)
	must(err)

	three, two := library.Capabilities{HasThreeStems: true}, library.Capabilities{HasTwoStems: true}
	synced := library.Capabilities{HasThreeStems: true, HasWordSync: true}
	for _, s := range []struct {
		entry, song string
		caps        library.Capabilities
		alignment   *library.Alignment
		lyrics      bool
	}{
		{"neil-diamond-sweet-caroline", "s-lib", library.Capabilities{}, nil, true},
		{"the-beatles-hey-jude", "s-up", library.Capabilities{}, nil, true},
		{"aretha-franklin-respect", "s-ready", synced, &library.Alignment{Lines: 10, Aligned: 8}, true},
		{"dolly-parton-jolene", "s-nolyrics", two, nil, false},
		{"village-people-y-m-c-a", "s-low", synced, &library.Alignment{Lines: 10, Aligned: 7, ShiftMs: -1440}, true},
		{"bee-gees-stayin-alive", "s-noword", three, nil, true},
		{"oasis-wonderwall", "s-cancel", library.Capabilities{}, nil, true},
		{"a-ha-take-on-me", "s-reviewed", synced, &library.Alignment{Lines: 10, Aligned: 2}, true},
		{"madonna-like-a-prayer", "s-broke", synced, &library.Alignment{Lines: 10, Aligned: 10}, true},
		{"michael-jackson-billie-jean", "s-shift", synced, &library.Alignment{Lines: 10, Aligned: 6, ShiftMs: 40}, true},
	} {
		putSong(t, db, s.song, s.song, "Artist", s.caps, s.alignment, s.lyrics)
		_, err := db.ExecContext(ctx, `UPDATE catalog SET song_id = ? WHERE id = ?`, s.song, s.entry)
		must(err)
	}
	// The user marked one reviewed (Looks good); the worker could not word-sync another.
	_, err = db.ExecContext(ctx, `UPDATE songs SET manifest = json_set(manifest, '$.reviewed', json('true')) WHERE id = 's-reviewed'`)
	must(err)
	_, err = db.ExecContext(ctx, `UPDATE songs SET manifest = json_set(manifest, '$.warnings',
		json('["The lead and backing split failed; this song has two stems.", "Word sync failed: the aligner ran out of memory"]')) WHERE id = 's-broke'`)
	must(err)
	claim(index.Job{Type: index.JobUpgrade, SongID: "s-lib"}, index.JobFailed, "The AI worker crashed.")
	claim(index.Job{Type: index.JobUpgrade, SongID: "s-up"}, index.JobQueued, "")
	cancel(index.Job{Type: index.JobUpgrade, SongID: "s-cancel"})
	if e := entries(t, c, Query{Q: "hey jude"})["the-beatles-hey-jude"]; e.Status != StatusInLibrary {
		t.Errorf("queued upgrade without a runner = %q, want %q: nothing runs it", e.Status, StatusInLibrary)
	}
	c.AI = ai.NewRunner(db, nil)

	all := entries(t, c, Query{Limit: 500})
	for id, want := range map[string]string{
		"queen-bohemian-rhapsody":      StatusNew,
		"abba-dancing-queen":           StatusFailed + ": Could not reach LRCLIB for the lyrics.",
		"toto-africa":                  StatusFetching,
		"journey-dont-stop-believin":   StatusQueued,
		"gloria-gaynor-i-will-survive": StatusUnavailable + ": No match.",
		"neil-diamond-sweet-caroline":  StatusInLibrary + ": The AI worker crashed.",
		"the-beatles-hey-jude":         StatusUpgrading,
		"aretha-franklin-respect":      StatusReady,
		"dolly-parton-jolene":          StatusReady,
		"village-people-y-m-c-a":       StatusNeedsReview + ": 7 of 10 lines word-synced; lyrics moved −1.4 s",
		"bee-gees-stayin-alive":        StatusNeedsReview + ": The lyrics are not word-synced.",
		"oasis-wonderwall":             StatusInLibrary,
		"a-ha-take-on-me":              StatusReady,
		"madonna-like-a-prayer":        StatusNeedsReview + ": Word sync failed: the aligner ran out of memory",
		"michael-jackson-billie-jean":  StatusNeedsReview + ": 6 of 10 lines word-synced", // a shift under 0.05 s is none
	} {
		e := all[id]
		got := e.Status
		if e.Error != "" {
			got += ": " + e.Error
		}
		if got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	if e := all["toto-africa"]; e.Job == nil || e.Job.Status != index.JobRunning || e.Job.Ahead != 0 || e.Job.StartedAt == "" {
		t.Errorf("fetching entry's job = %+v, want running, started", e.Job)
	}
	if e := all["journey-dont-stop-believin"]; e.Job == nil || *e.Job != (EntryJob{Status: index.JobQueued, Ahead: 1}) {
		t.Errorf("queued entry's job = %+v, want queued behind the running one", e.Job)
	}
	// A song waiting for stems can be added already.
	if e := all["the-beatles-hey-jude"]; e.SongID != "s-up" || e.Job == nil || *e.Job != (EntryJob{Status: index.JobQueued}) {
		t.Errorf("upgrading entry = %+v, job %+v; want its song and its queued upgrade", e, e.Job)
	}
	if e := all["queen-bohemian-rhapsody"]; e.Job != nil {
		t.Errorf("entry with a cancelled fetch has job %+v", e.Job)
	}
	if e := all["aretha-franklin-respect"]; e.SongID != "s-ready" || e.Capabilities == nil || !e.Capabilities.HasWordSync ||
		e.Alignment == nil || e.Alignment.Aligned != 8 || e.DurationMs != 1000 {
		t.Errorf("ready entry = %+v, want its song's details", e)
	}
	review, err := c.Search(ctx, Query{Status: StatusNeedsReview})
	if err != nil || len(review) != 4 {
		t.Errorf("needs_review = %+v, %v; want 4 entries", review, err)
	}
	if ready, err := c.Search(ctx, Query{Status: StatusReady, Limit: 1}); err != nil || len(ready) != 1 {
		t.Errorf("ready, limit 1 = %+v, %v", ready, err)
	}
}

func TestFetch(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	audio := filepath.Join(t.TempDir(), "upload.m4a")
	if err := os.WriteFile(audio, []byte("m4a audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrclib := fakeLRCLIB(t, map[string]string{
		"Africa":             `[{"id":7,"duration":296,"syncedLyrics":"[00:31.62]Paper lanterns drift\n[00:40.00]over quiet water","albumName":"Toto IV"}]`,
		"Dancing Queen":      `[{"duration":231,"syncedLyrics":"[00:20.00]Shoes tap the floor"}]`,
		"Sweet Caroline":     `[{"duration":203,"syncedLyrics":"[00:10.00]Blue kites at noon"}]`,
		"Livin' on a Prayer": `[{"duration":250,"syncedLyrics":"[00:10.00]Small boats in the rain"}]`,
	})
	online := &fakeOnline{audio: audio, found: map[string][]sources.Candidate{
		"Toto - Africa": {
			{ID: "AAAAAAAAAAA", Title: "Toto - Africa (Karaoke Version)", Channel: "Sing King", DurationMs: 296000},
			{ID: "BBBBBBBBBBB", Title: "Africa", Channel: "Toto - Topic", DurationMs: 297000},
		},
		"ABBA - Dancing Queen":          {{ID: "CCCCCCCCCCC", Title: "Dancing Queen (Official Video)", Channel: "ABBA", DurationMs: 240000}},
		"Neil Diamond - Sweet Caroline": {{ID: "DDDDDDDDDDD", Title: "Sweet Caroline", Channel: "Neil Diamond - Topic", DurationMs: 203000}},
		// What a yt-dlp that YouTube changed under returns: results without lengths.
		"Bon Jovi - Livin' on a Prayer": {{ID: "EEEEEEEEEEE", Title: "Livin' on a Prayer", Channel: "Bon Jovi - Topic"}},
	}}
	c := New(db, nil, lrclib, func() string { return dir }, nil)
	c.online = online
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	// again runs an entry's queued fetch; run queues it first.
	again := func(id string) index.Job {
		t.Helper()
		j, ok, err := index.NextJob(ctx, db, index.JobDownload)
		if !ok || err != nil || j.CatalogID != id {
			t.Fatalf("NextJob = %+v, %v, %v", j, ok, err)
		}
		c.fetch(ctx, j, dir)
		done, _, err := index.LatestJob(ctx, db, index.JobDownload, "", id)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	run := func(id string) index.Job {
		t.Helper()
		if _, err := c.Enqueue(ctx, id); err != nil {
			t.Fatal(err)
		}
		return again(id)
	}

	j := run("toto-africa")
	if j.Status != index.JobDone || j.SongID == "" {
		t.Fatalf("Africa's job = %+v, want done with its song", j)
	}
	if e := entries(t, c, Query{Q: "africa toto"})["toto-africa"]; e.SongID != j.SongID || e.Status != StatusInLibrary || e.DurationMs != 297000 {
		t.Errorf("Africa = %+v, want in the library", e)
	}
	s, err := index.GetSong(ctx, db, j.SongID)
	if err != nil {
		t.Fatal(err)
	}
	var m library.Manifest
	if err := json.Unmarshal(s.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "Toto - Africa [BBBBBBBBBBB].ksong"); s.Path != want || m.Album != "Toto IV" || m.Year != 1982 ||
		m.Decade != "1980s" || !slices.Equal(m.Genres, []string{"Rock"}) || m.Source.Reference != sources.WatchURL("BBBBBBBBBBB") ||
		m.Source.Lyrics == nil || *m.Source.Lyrics != (library.LyricsSource{Provider: "lrclib", ID: "7"}) || m.DuetMode != "solo" {
		t.Errorf("saved %s: %+v", s.Path, m)
	}
	if !slices.Equal(online.forgot, []string{"BBBBBBBBBBB"}) {
		t.Errorf("forgot %q, want the saved upload's cached audio gone", online.forgot)
	}
	if doc := lyrics.Parse(s.Lyrics, m.DurationMs); doc == nil || doc.TimingGranularity != "line" || len(doc.Lines) != 2 {
		t.Errorf("saved lyrics = %q", s.Lyrics)
	}

	if j := run("queen-bohemian-rhapsody"); j.Status != index.JobFailed || j.Error != string(noLyrics) {
		t.Errorf("without synced lyrics: job = %+v", j)
	}
	online.queries = nil
	if j := run("abba-dancing-queen"); j.Status != index.JobFailed || j.Error != string(noUpload) {
		t.Errorf("without a matching upload: job = %+v", j)
	}
	if want := []string{"ABBA - Dancing Queen", "ABBA Dancing Queen audio"}; !slices.Equal(online.queries, want) {
		t.Errorf("searched %q, want %q", online.queries, want)
	}
	online.audio = ""
	if j := run("neil-diamond-sweet-caroline"); j.Status != index.JobFailed || j.Error != "Could not fetch this song's audio." {
		t.Errorf("when the download breaks: job = %+v", j)
	}
	all := entries(t, c, Query{Limit: 500})
	for id, want := range map[string]string{
		"queen-bohemian-rhapsody":     StatusUnavailable + ": " + string(noLyrics),
		"abba-dancing-queen":          StatusUnavailable + ": " + string(noUpload),
		"neil-diamond-sweet-caroline": StatusFailed + ": Could not fetch this song's audio.",
	} {
		if got := all[id].Status + ": " + all[id].Error; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	online.err = errors.New("yt-dlp: exit status 1: ERROR: [youtube] DDDDDDDDDDD: Sign in to confirm you’re not a bot")
	j = run("neil-diamond-sweet-caroline")
	if j.Status != index.JobQueued || j.Error != sources.Explain(online.err)+" Encore tries again in 5 minutes." ||
		j.NotBefore < time.Now().Add(4*time.Minute).UnixNano() {
		t.Errorf("when YouTube asks for a bot check: job = %+v, want it to wait 5 minutes", j)
	}
	if _, ok, err := index.NextJob(ctx, db, index.JobDownload); ok || err != nil {
		t.Errorf("NextJob claimed a waiting job: %v, %v", ok, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = 0 WHERE id = ?`, j.ID); err != nil {
		t.Fatal(err)
	}
	if j := again("neil-diamond-sweet-caroline"); j.Status != index.JobFailed || j.Attempts != 2 || j.Error != sources.Explain(online.err) || j.Error == "" {
		t.Errorf("when YouTube blocks the download again: job = %+v, want yt-dlp's reason", j)
	}
	if j := run("bon-jovi-livin-on-a-prayer"); j.Status != index.JobFailed || j.Error != "yt-dlp returned no usable results; it may need updating." {
		t.Errorf("when no result has a length: job = %+v", j)
	}
	if e := entries(t, c, Query{Q: "prayer"})["bon-jovi-livin-on-a-prayer"]; e.Status != StatusFailed {
		t.Errorf("Livin' on a Prayer = %+v, want failed, not unavailable", e)
	}

	// Saved since with Save Offline, under YouTube's names: linked, not saved a second time.
	if err := index.PutSong(ctx, db, index.Song{
		ID: "s-saved", Path: "/music/saved.ksong", Title: "Sweet Caroline (Audio)", Artist: "NeilDiamondVEVO",
		Manifest: []byte(`{"source":{"type":"external_adapter","reference":"` + sources.WatchURL("DDDDDDDDDDD") + `"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	if j := run("neil-diamond-sweet-caroline"); j.Status != index.JobDone || j.SongID != "s-saved" {
		t.Errorf("with its upload in the library: job = %+v, want done with that song", j)
	}
}

func TestResolve(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	start, end := int64(10000), int64(12000)
	words := &lyrics.Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: []lyrics.Line{{
		ID: "l1", StartMs: &start, EndMs: &end, Singer: "A", Text: "Tin roofs",
		Tokens: []lyrics.Token{{Text: "Tin ", StartMs: 10000, EndMs: 11000}, {Text: "roofs", StartMs: 11000, EndMs: 12000}},
	}}}
	record := func(id string, ms int64, timed bool) lyrics.Record {
		r := lyrics.Record{ID: id, DurationMs: ms, Synced: "[00:10.00]Tin roofs hum\n[00:12.00]under copper rain", Lines: 2}
		if timed {
			r.Words = words
		}
		return r
	}
	online := &fakeOnline{audio: writeAudio(t), fail: "CCCCCCCCCCC", found: map[string][]sources.Candidate{
		// Only the second recording, three seconds shorter, has an upload.
		"Toto Africa audio": {{ID: "BBBBBBBBBBB", Title: "Africa", Channel: "Toto - Topic", DurationMs: 225400}},
		"ABBA - Dancing Queen": {
			{ID: "CCCCCCCCCCC", Title: "Dancing Queen", Channel: "ABBA - Topic", DurationMs: 231000},
			{ID: "EEEEEEEEEEE", Title: "ABBA - Dancing Queen (Official Lyric Video)", Channel: "ABBA", DurationMs: 231000},
		},
		"Neil Diamond - Sweet Caroline":        {{ID: "DDDDDDDDDDD", Title: "Sweet Caroline", Channel: "Neil Diamond - Topic", DurationMs: 204500}},
		"Lady Gaga & Bradley Cooper - Shallow": {{ID: "FFFFFFFFFFF", Title: "Shallow", Channel: "Lady Gaga - Topic", DurationMs: 216000}},
	}}
	c := New(db, nil, nil, func() string { return dir }, nil)
	c.online, c.lrclib = online, &fakeRecords{clusters: map[string][]lyrics.Cluster{
		"Africa": {
			{DurationMs: 228000, Votes: 8, Records: []lyrics.Record{record("1", 228000, false)}},
			// The best record is another edit, 1.6 s longer than the upload: the upload's own is saved.
			{DurationMs: 225000, Votes: 7, Records: []lyrics.Record{record("9", 227000, true), record("2", 225000, true), record("3", 225000, false)}},
		},
		"Dancing Queen":  {{DurationMs: 231000, Votes: 3, Records: []lyrics.Record{record("4", 231000, false)}}},
		"Sweet Caroline": {{DurationMs: 203000, Votes: 2, Records: []lyrics.Record{record("5", 203000, true)}}},
		"Shallow":        {{DurationMs: 216000, Votes: 4, Records: []lyrics.Record{record("6", 216000, false)}}},
	}}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		entry, upload, record, timing string
		duet                          bool
	}{
		{"toto-africa", "BBBBBBBBBBB", "2", "word", false},                 // the second recording; its word record, 0.4 s off
		{"abba-dancing-queen", "EEEEEEEEEEE", "4", "line", false},          // the first upload's download fails
		{"neil-diamond-sweet-caroline", "DDDDDDDDDDD", "5", "line", false}, // the word record is 1.5 s off: its LRC
		{"lady-gaga-bradley-cooper-shallow", "FFFFFFFFFFF", "6", "line", true},
	} {
		id, err := c.resolve(ctx, tc.entry, dir, "")
		if err != nil {
			t.Errorf("%s: %v", tc.entry, err)
			continue
		}
		m := manifest(t, db, id)
		s, err := index.GetSong(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		doc := lyrics.Parse(s.Lyrics, m.DurationMs)
		if m.Source.Reference != sources.WatchURL(tc.upload) || m.Source.Lyrics == nil || m.Source.Lyrics.ID != tc.record ||
			doc == nil || doc.TimingGranularity != tc.timing || m.Capabilities.HasWordSync != (tc.timing == "word") ||
			(m.DuetMode == "duet") != tc.duet || tc.duet && len(m.Singers) != 2 {
			t.Errorf("%s: saved %+v with %s lyrics, want upload %s, record %s, %s timing, duet %v", tc.entry, m, doc.TimingGranularity, tc.upload, tc.record, tc.timing, tc.duet)
		}
	}
	if want := []string{"BBBBBBBBBBB", "EEEEEEEEEEE", "DDDDDDDDDDD", "FFFFFFFFFFF"}; !slices.Equal(online.forgot, want) {
		t.Errorf("forgot %q, want each saved upload's cache: %q", online.forgot, want)
	}
}

func TestPickedUpload(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	record := func(id string, ms int64) lyrics.Record {
		return lyrics.Record{ID: id, DurationMs: ms, Synced: "[00:10.00]Tin roofs hum\n[00:12.00]under copper rain", Lines: 2}
	}
	online := &fakeOnline{audio: writeAudio(t), found: map[string][]sources.Candidate{
		"Toto - Africa": {
			{ID: "AAAAAAAAAAA", Title: "Toto - Africa (Karaoke Version)", Channel: "Sing King", DurationMs: 228000},
			{ID: "BBBBBBBBBBB", Title: "Africa", Channel: "Toto - Topic", DurationMs: 228000},
			{ID: "CCCCCCCCCCC", Title: "Toto - Africa (Official HD Video)", Channel: "TotoVEVO", DurationMs: 228500},
		},
	}, info: map[string]sources.Track{
		"BBBBBBBBBBB": {Title: "Africa", Channel: "Toto - Topic", Duration: 228},
		"CCCCCCCCCCC": {Title: "Toto - Africa (Official HD Video)", Channel: "TotoVEVO", Duration: 228.5},
		"DDDDDDDDDDD": {Title: "Dancing Queen (fan upload)", Channel: "Somebody", Duration: 239.5},
		"EEEEEEEEEEE": {Title: "Dancing Queen live stream", Channel: "Somebody"},
	}}
	c := New(db, nil, nil, func() string { return dir }, ai.NewRunner(db, nil))
	c.online, c.lrclib = online, &fakeRecords{clusters: map[string][]lyrics.Cluster{
		"Africa":        {{DurationMs: 228000, Votes: 3, Records: []lyrics.Record{record("1", 228000)}}},
		"Dancing Queen": {{DurationMs: 231000, Votes: 3, Records: []lyrics.Record{record("4", 231000)}}, {DurationMs: 240000, Votes: 1, Records: []lyrics.Record{record("5", 240000)}}},
	}}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	// fetch runs an entry's queued fetch and returns how it ended.
	fetch := func(id string) index.Job {
		t.Helper()
		j, ok, err := index.NextJob(ctx, db, index.JobDownload)
		if !ok || err != nil || j.CatalogID != id {
			t.Fatalf("NextJob = %+v, %v, %v", j, ok, err)
		}
		c.fetch(ctx, j, dir)
		done, _, err := index.LatestJob(ctx, db, index.JobDownload, "", id)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	if _, err := c.Enqueue(ctx, "toto-africa"); err != nil {
		t.Fatal(err)
	}
	old := fetch("toto-africa").SongID
	if got := manifest(t, db, old).Source.Reference; got != sources.WatchURL("BBBBBBBBBBB") {
		t.Fatalf("fetched %s, want the Topic upload", got)
	}

	if got, err := c.Candidates(ctx, "toto-africa"); err != nil || len(got) != 1 || got[0].ID != "CCCCCCCCCCC" {
		t.Errorf("Candidates = %+v, %v; want the other ranked upload only", got, err)
	}
	if got, err := c.Candidates(ctx, "queen-bohemian-rhapsody"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("Candidates without synced lyrics = %+v, %v; want none", got, err)
	}
	if _, err := c.Candidates(ctx, "no-such-song"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Candidates(unknown entry) = %v, want ErrNotFound", err)
	}
	if _, err := (&Catalog{DB: db, online: online}).Candidates(ctx, "toto-africa"); !errors.Is(err, ErrNoOnline) {
		t.Errorf("Candidates without LRCLIB = %v, want ErrNoOnline", err)
	}
	if _, err := c.EnqueueUpload(ctx, "no-such-song", "CCCCCCCCCCC"); !errors.Is(err, ErrNotFound) {
		t.Errorf("EnqueueUpload(unknown entry) = %v, want ErrNotFound", err)
	}

	// The upload the user picks replaces the song, which goes to the trash.
	j, err := c.EnqueueUpload(ctx, "toto-africa", "CCCCCCCCCCC")
	if err != nil || j.Status != index.JobQueued || j.Priority == 0 {
		t.Fatalf("EnqueueUpload = %+v, %v; want a queued fetch at the front", j, err)
	}
	if err := c.Load(ctx); err != nil || c.picked(ctx, "toto-africa") != "CCCCCCCCCCC" { // as at the next start
		t.Fatalf("pick after Load = %q, %v; want it kept", c.picked(ctx, "toto-africa"), err)
	}
	if e := entries(t, c, Query{Q: "africa"})["toto-africa"]; e.Status != StatusQueued || e.Job == nil || e.SongID != old {
		t.Errorf("entry while its replace waits = %+v, want queued with its job, on its song still", e)
	}
	done := fetch("toto-africa")
	if done.Status != index.JobDone || done.SongID == old {
		t.Fatalf("picked upload's fetch = %+v, want done with a new song", done)
	}
	if m := manifest(t, db, done.SongID); m.Source.Reference != sources.WatchURL("CCCCCCCCCCC") || m.Source.Lyrics == nil || m.Source.Lyrics.ID != "1" {
		t.Errorf("saved %+v, want the picked upload", m)
	}
	if e := entries(t, c, Query{Q: "africa"})["toto-africa"]; e.SongID != done.SongID {
		t.Errorf("entry = %+v, want linked to the new song", e)
	}
	if _, err := index.GetSong(ctx, db, old); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("old song still indexed: %v", err)
	}
	if trashed, _ := os.ReadDir(filepath.Join(dir, ".encore-trash")); len(trashed) != 1 {
		t.Errorf("trash holds %v, want the old bundle", trashed)
	}
	if up, _, _ := index.LatestJob(ctx, db, index.JobUpgrade, old, ""); up.Status != index.JobCancelled {
		t.Errorf("old song's upgrade = %+v, want cancelled", up)
	}
	if up, ok, _ := index.ActiveJob(ctx, db, index.JobUpgrade, done.SongID, ""); !ok || up.Priority == 0 {
		t.Errorf("new song's upgrade = %+v, %v; want queued at the front", up, ok)
	}
	if got := c.picked(ctx, "toto-africa"); got != "" {
		t.Errorf("pick after its fetch = %q, want none", got)
	}

	// A pasted link rescues an unavailable song, with the lyrics of the recording of its length.
	if _, err := c.Enqueue(ctx, "abba-dancing-queen"); err != nil {
		t.Fatal(err)
	}
	if j := fetch("abba-dancing-queen"); j.Status != index.JobFailed {
		t.Fatalf("Dancing Queen without uploads = %+v, want failed", j)
	}
	if _, err := c.EnqueueUpload(ctx, "abba-dancing-queen", "DDDDDDDDDDD"); err != nil {
		t.Fatal(err)
	}
	rescued := fetch("abba-dancing-queen")
	if m := manifest(t, db, rescued.SongID); rescued.Status != index.JobDone || m.Source.Reference != sources.WatchURL("DDDDDDDDDDD") ||
		m.Source.Lyrics == nil || m.Source.Lyrics.ID != "5" {
		t.Errorf("rescued %+v: %+v, want the pasted upload with the 240 s recording's lyrics", rescued, m)
	}
	// A pick that can't be fetched leaves the song as it is.
	if _, err := c.EnqueueUpload(ctx, "abba-dancing-queen", "EEEEEEEEEEE"); err != nil {
		t.Fatal(err)
	}
	if j := fetch("abba-dancing-queen"); j.Status != index.JobFailed || j.Error != "The upload you picked has no length: live streams can't be saved." {
		t.Errorf("a live stream's fetch = %+v, want failed", j)
	}
	if up, ok, _ := index.ActiveJob(ctx, db, index.JobUpgrade, rescued.SongID, ""); ok { // its split, which this test runs not
		if _, err := index.CancelJob(ctx, db, up.ID); err != nil {
			t.Fatal(err)
		}
	}
	if e := entries(t, c, Query{Q: "dancing queen"})["abba-dancing-queen"]; e.SongID != rescued.SongID || c.picked(ctx, e.ID) != "" ||
		e.Status != StatusInLibrary || e.Error != "The upload you picked has no length: live streams can't be saved." {
		t.Errorf("entry = %+v, want its song kept, the pick gone and why it failed", e)
	}
	// Removing the song makes the entry new again, not that failed replace.
	if err := RemoveSong(ctx, db, c.AI, rescued.SongID); err != nil {
		t.Fatal(err)
	}
	if e := entries(t, c, Query{Q: "dancing queen"})["abba-dancing-queen"]; e.Status != StatusNew || e.Error != "" {
		t.Errorf("entry after its song was removed = %+v, want new", e)
	}

	// A pick made while another one downloads is fetched next, not dropped.
	online.onAudio = func(string) {
		online.onAudio = nil
		if _, err := c.EnqueueUpload(ctx, "toto-africa", "CCCCCCCCCCC"); err != nil {
			t.Error(err)
		}
	}
	if _, err := c.EnqueueUpload(ctx, "toto-africa", "BBBBBBBBBBB"); err != nil {
		t.Fatal(err)
	}
	fetch("toto-africa")
	if e := entries(t, c, Query{Q: "africa"})["toto-africa"]; manifest(t, db, e.SongID).Source.Reference != sources.WatchURL("BBBBBBBBBBB") ||
		e.Status != StatusQueued {
		t.Errorf("after the first pick's fetch: %+v, want its song, and the second pick queued", e)
	}
	if got := fetch("toto-africa"); manifest(t, db, got.SongID).Source.Reference != sources.WatchURL("CCCCCCCCCCC") || c.picked(ctx, "toto-africa") != "" {
		t.Errorf("second pick's fetch = %+v, want the second pick, and no pick left", got)
	}

	// A replace cancelled as it downloads saves nothing: no second bundle nothing links.
	before, _ := os.ReadDir(dir)
	online.onAudio = func(string) {
		online.onAudio = nil
		if j, ok, _ := index.ActiveJob(ctx, db, index.JobDownload, "", "toto-africa"); ok {
			_, _ = index.CancelJob(ctx, db, j.ID)
			c.Cancel(j.ID)
		}
	}
	if _, err := c.EnqueueUpload(ctx, "toto-africa", "BBBBBBBBBBB"); err != nil {
		t.Fatal(err)
	}
	if got := fetch("toto-africa"); got.Status != index.JobCancelled {
		t.Errorf("cancelled replace = %+v", got)
	}
	if after, _ := os.ReadDir(dir); len(after) != len(before) {
		t.Errorf("music folder went from %d to %d entries, want no new bundle", len(before), len(after))
	}

	c.Library = func() string { return "" }
	if _, err := c.EnqueueUpload(ctx, "toto-africa", "CCCCCCCCCCC"); !errors.Is(err, ErrNoLibrary) {
		t.Errorf("EnqueueUpload without a music folder = %v, want ErrNoLibrary", err)
	}
}

func TestLink(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	// Not the original recording, or not an online save the AI worker can upgrade: never linked.
	putSaved(t, db, "Africa (Karaoke Version)", "Toto", "AAAAAAAAAAA")
	putSaved(t, db, "Dancing Queen (Live)", "ABBA", "CCCCCCCCCCC")
	if err := index.PutSong(ctx, db, index.Song{
		ID: "s-mp3", Path: "/music/Journey - Don't Stop Believin'.mp3", Title: "Don't Stop Believin'", Artist: "Journey",
		Manifest: []byte(`{"source":{"type":"local_folder","reference":"Journey - Don't Stop Believin'.mp3"}}`),
	}); err != nil {
		t.Fatal(err)
	}
	saved := putSaved(t, db, "Sweet Caroline", "Neil Diamond", "DDDDDDDDDDD")
	c := New(db, nil, nil, nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	all := entries(t, c, Query{Limit: 500})
	for _, id := range []string{"toto-africa", "abba-dancing-queen", "journey-dont-stop-believin"} {
		if e := all[id]; e.SongID != "" || e.Status != StatusNew {
			t.Errorf("%s = %+v, want not linked", id, e)
		}
	}
	if e := all["neil-diamond-sweet-caroline"]; e.SongID != saved || e.Status != StatusInLibrary {
		t.Errorf("Sweet Caroline = %+v, want linked to its online save", e)
	}
}

func TestEnqueue(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	t.Setenv("PATH", t.TempDir()) // no yt-dlp
	c := New(db, sources.NewYtDlp(t.TempDir()), lyrics.NewLRCLIB("test"), nil, nil)
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Enqueue(ctx, "no-such-song"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Enqueue(unknown) = %v, want ErrNotFound", err)
	}
	if _, err := c.Enqueue(ctx, "queen-bohemian-rhapsody"); !errors.Is(err, ErrNoOnline) {
		t.Errorf("Enqueue without yt-dlp = %v, want ErrNoOnline", err)
	}
	c.online = &fakeOnline{}
	if _, err := c.EnqueuePack(ctx, "classics"); !errors.Is(err, ErrNoLibrary) {
		t.Errorf("EnqueuePack without a music folder = %v, want ErrNoLibrary", err)
	}
	c.Library = t.TempDir

	if _, err := db.ExecContext(ctx, `UPDATE catalog SET unavailable = 1, error = 'No match.' WHERE id = 'queen-bohemian-rhapsody'`); err != nil {
		t.Fatal(err)
	}
	j, err := c.Enqueue(ctx, "queen-bohemian-rhapsody")
	if err != nil || j.Type != index.JobDownload || j.Status != index.JobQueued || j.CatalogID != "queen-bohemian-rhapsody" {
		t.Fatalf("Enqueue = %+v, %v", j, err)
	}
	if len(c.wake) != 1 {
		t.Error("Enqueue did not wake Run")
	}
	if again, err := c.Enqueue(ctx, "queen-bohemian-rhapsody"); err != nil || again.ID != j.ID {
		t.Errorf("Enqueue again = %+v, %v; want job %s", again, err, j.ID)
	}
	if e := entries(t, c, Query{Q: "bohemian"})["queen-bohemian-rhapsody"]; e.Status != StatusQueued || e.Error != "" {
		t.Errorf("queued entry = %+v, want the last attempt forgotten", e)
	}

	africa := putSaved(t, db, "Africa", "Toto", "BBBBBBBBBBB") // saved after Load
	if j, err := c.Enqueue(ctx, "toto-africa"); err != nil || j.Status != index.JobDone || j.SongID != africa {
		t.Errorf("Enqueue(in the library) = %+v, %v; want a done job naming the song", j, err)
	}
	upgrade, err := index.AddJob(ctx, db, index.Job{Type: index.JobUpgrade, SongID: africa})
	if err != nil {
		t.Fatal(err)
	}
	if j, err := c.Enqueue(ctx, "toto-africa"); err != nil || j.Status != index.JobDone {
		t.Errorf("Enqueue(upgrade queued, no runner) = %+v, %v; want a done job", j, err)
	}
	c.AI = ai.NewRunner(db, nil)
	if j, err := c.Enqueue(ctx, "toto-africa"); err != nil || j.ID != upgrade.ID {
		t.Errorf("Enqueue(upgrading) = %+v, %v; want the upgrade job", j, err)
	}

	if _, err := c.EnqueuePack(ctx, "no-such-pack"); !errors.Is(err, ErrNotFound) {
		t.Errorf("EnqueuePack(unknown) = %v, want ErrNotFound", err)
	}
	packs, _ := readPacks()
	// Bohemian Rhapsody is queued already and Africa is in the library.
	if jobs, err := c.EnqueuePack(ctx, "classics"); err != nil || len(jobs) != packs[0].Count-2 {
		t.Errorf("EnqueuePack = %d jobs, %v; want %d", len(jobs), err, packs[0].Count-2)
	}
	if jobs, err := c.EnqueuePack(ctx, "classics"); err != nil || len(jobs) != 0 {
		t.Errorf("EnqueuePack again = %d jobs, %v; want none", len(jobs), err)
	}
}

func TestRun(t *testing.T) {
	db := openDB(t)
	dir := t.TempDir()
	audio := filepath.Join(t.TempDir(), "upload.m4a")
	if err := os.WriteFile(audio, []byte("m4a audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(db, nil, fakeLRCLIB(t, map[string]string{"Africa": `[{"duration":296,"syncedLyrics":"[00:31.62]Paper lanterns drift"}]`}),
		func() string { return dir }, nil)
	c.online = &fakeOnline{audio: audio, found: map[string][]sources.Candidate{
		"Toto - Africa": {{ID: "BBBBBBBBBBB", Title: "Africa", Channel: "Toto - Topic", DurationMs: 296000}},
	}}
	if err := c.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { c.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()
	if _, err := c.Enqueue(ctx, "toto-africa"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if j, _, _ := index.LatestJob(ctx, db, index.JobDownload, "", "toto-africa"); j.Status == index.JobDone {
			return
		}
	}
	t.Fatal("Run did not fetch the queued song")
}

func TestQueueOrder(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	c := New(db, nil, fakeLRCLIB(t, map[string]string{
		"Someone Like You":     `[{"duration":285,"syncedLyrics":"[00:10.00]Grey gulls over the pier"}]`,
		"Don't Stop Believin'": `[{"duration":251,"syncedLyrics":"[00:10.00]Lamps along the road"}]`,
	}), func() string { return dir }, ai.NewRunner(db, nil))
	c.online = &fakeOnline{audio: writeAudio(t), found: map[string][]sources.Candidate{
		"Adele - Someone Like You":       {{ID: "FFFFFFFFFFF", Title: "Someone Like You", Channel: "Adele - Topic", DurationMs: 285000}},
		"Journey - Don't Stop Believin'": {{ID: "GGGGGGGGGGG", Title: "Don't Stop Believin'", Channel: "Journey - Topic", DurationMs: 251000}},
	}}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	pack, err := c.EnqueuePack(ctx, "80s")
	if err != nil || len(pack) < 3 || pack[0].CatalogID != "journey-dont-stop-believin" || pack[0].Priority != 0 {
		t.Fatalf("EnqueuePack = %+v, %v", pack, err)
	}
	first, ok, err := index.NextJob(ctx, db, index.JobDownload)
	if !ok || err != nil || first.ID != pack[0].ID {
		t.Fatalf("NextJob = %+v, %v, %v; want the pack's first", first, ok, err)
	}
	single, err := c.Enqueue(ctx, "adele-someone-like-you")
	if err != nil {
		t.Fatal(err)
	}
	all := entries(t, c, Query{Limit: 500})
	for id, want := range map[string]EntryJob{
		"adele-someone-like-you": {Status: index.JobQueued, Ahead: 1}, // behind the running fetch only
		pack[1].CatalogID:        {Status: index.JobQueued, Ahead: 2},
		pack[2].CatalogID:        {Status: index.JobQueued, Ahead: 3},
	} {
		if e := all[id]; e.Status != StatusQueued || e.Job == nil || *e.Job != want {
			t.Errorf("%s = %s, job %+v; want %+v", id, e.Status, e.Job, want)
		}
	}

	c.fetch(ctx, first, dir)
	next, ok, err := index.NextJob(ctx, db, index.JobDownload)
	if !ok || err != nil || next.ID != single.ID {
		t.Fatalf("NextJob = %+v, %v, %v; want the single Get before the rest of the pack", next, ok, err)
	}
	c.fetch(ctx, next, dir)
	all = entries(t, c, Query{Limit: 500})
	for id, want := range map[string]EntryJob{
		"adele-someone-like-you":     {Status: index.JobQueued, Ahead: 0}, // its upgrade inherits its place
		"journey-dont-stop-believin": {Status: index.JobQueued, Ahead: 1},
	} {
		if e := all[id]; e.Status != StatusUpgrading || e.SongID == "" || e.Job == nil || *e.Job != want {
			t.Errorf("%s = %+v, job %+v; want upgrading with its song, job %+v", id, e, e.Job, want)
		}
	}
}

func TestFetchStops(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	c := New(db, nil, fakeLRCLIB(t, map[string]string{"Africa": `[{"duration":296,"syncedLyrics":"[00:31.62]Paper lanterns drift"}]`}),
		func() string { return dir }, nil)
	c.online = &fakeOnline{block: true}
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	claim := func() index.Job {
		t.Helper()
		if _, err := c.Enqueue(ctx, "toto-africa"); err != nil {
			t.Fatal(err)
		}
		j, ok, err := index.NextJob(ctx, db, index.JobDownload)
		if !ok || err != nil {
			t.Fatalf("NextJob = %v, %v", ok, err)
		}
		return j
	}
	latest := func() index.Job {
		t.Helper()
		j, _, err := index.LatestJob(ctx, db, index.JobDownload, "", "toto-africa")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}

	defer func(d time.Duration) { fetchTimeout = d }(fetchTimeout)
	fetchTimeout = 50 * time.Millisecond
	c.fetch(ctx, claim(), dir)
	if j := latest(); j.Status != index.JobFailed || j.Error != "Fetching this song took longer than 10 minutes." {
		t.Errorf("a fetch that hangs = %+v, want failed when its time is up", j)
	}

	fetchTimeout = time.Minute
	j := claim()
	done := make(chan struct{})
	go func() { defer close(done); c.fetch(ctx, j, dir) }()
	if _, err := index.CancelJob(ctx, db, j.ID); err != nil { // as the API does: the job first
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !c.Cancel(j.ID); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Cancel never found the running fetch")
		}
	}
	<-done
	if j := latest(); j.Status != index.JobCancelled {
		t.Errorf("cancelled fetch = %+v, want it to stay cancelled", j)
	}
	if e := entries(t, c, Query{Q: "africa toto"})["toto-africa"]; e.Status != StatusNew || e.Job != nil {
		t.Errorf("entry after a cancel = %+v, want new", e)
	}
	if c.Cancel(j.ID) {
		t.Error("Cancel stopped a fetch that had ended")
	}

	// Quitting mid-fetch puts it back as it was: not a try, and not a crash for the next start.
	quitCtx, quit := context.WithCancel(ctx)
	quit()
	c.fetch(quitCtx, claim(), dir)
	if err := index.RequeueRunning(ctx, db); err != nil {
		t.Fatal(err)
	}
	if j := latest(); j.Status != index.JobQueued || j.Attempts != 0 || j.Stops != 0 {
		t.Errorf("fetch after a quit = %+v, want it queued as before", j)
	}

	// Network trouble: one more try five minutes later, then it fails.
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	c.Lyrics.BaseURL = srv.URL
	j = claim()
	c.fetch(ctx, j, dir)
	const unreachable = "Could not reach LRCLIB for the lyrics."
	if j := latest(); j.Status != index.JobQueued || j.Error != unreachable+" Encore tries again in 5 minutes." ||
		j.NotBefore < time.Now().Add(4*time.Minute).UnixNano() {
		t.Errorf("fetch without a network = %+v, want it to wait 5 minutes", j)
	}
	if e := entries(t, c, Query{Q: "africa toto"})["toto-africa"]; e.Status != StatusQueued || e.Error != unreachable+" Encore tries again in 5 minutes." {
		t.Errorf("waiting entry = %+v, want queued saying why", e)
	}
	if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = 0 WHERE id = ?`, j.ID); err != nil {
		t.Fatal(err)
	}
	if again, ok, err := index.NextJob(ctx, db, index.JobDownload); !ok || err != nil || again.ID != j.ID {
		t.Fatalf("NextJob = %+v, %v, %v; want the waiting job", again, ok, err)
	} else {
		c.fetch(ctx, again, dir)
	}
	if j := latest(); j.Status != index.JobFailed || j.Error != unreachable {
		t.Errorf("second fetch without a network = %+v, want failed", j)
	}
}

// A failed fetch retried once the user saved the song links that copy: no second one.
func TestRetryAfterOwnCopy(t *testing.T) {
	ctx := t.Context()
	db := openDB(t)
	dir := t.TempDir()
	online := &fakeOnline{} // finds nothing
	c := New(db, nil, fakeLRCLIB(t, map[string]string{"Africa": `[{"duration":296,"syncedLyrics":"[00:31.62]Paper lanterns drift"}]`}),
		func() string { return dir }, nil)
	c.online = online
	if err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	fetchNext := func() index.Job {
		t.Helper()
		j, ok, err := index.NextJob(ctx, db, index.JobDownload)
		if !ok || err != nil {
			t.Fatalf("NextJob = %v, %v", ok, err)
		}
		c.fetch(ctx, j, dir)
		j, _, err = index.LatestJob(ctx, db, index.JobDownload, "", "toto-africa")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if _, err := c.Enqueue(ctx, "toto-africa"); err != nil {
		t.Fatal(err)
	}
	if j := fetchNext(); j.Status != index.JobFailed {
		t.Fatalf("first fetch = %+v, want failed", j)
	}
	searches := len(online.queries)
	own := putSaved(t, db, "Africa", "Toto", "BBBBBBBBBBB") // saved, not yet linked
	if _, err := index.RetryFailed(ctx, db, index.JobDownload); err != nil {
		t.Fatal(err)
	}
	if j := fetchNext(); j.Status != index.JobDone || j.SongID != own || len(online.queries) != searches {
		t.Errorf("retried fetch = %+v after searches %q, want done with the user's copy and no new search", j, online.queries)
	}
}

func TestOfflineFolder(t *testing.T) {
	db := openDB(t)
	drive := filepath.Join(t.TempDir(), "drive") // unplugged: not there
	c := New(db, nil, fakeLRCLIB(t, map[string]string{"Africa": `[{"duration":296,"syncedLyrics":"[00:31.62]Paper lanterns drift"}]`}),
		func() string { return drive }, nil)
	c.online = &fakeOnline{audio: writeAudio(t), found: map[string][]sources.Candidate{
		"Toto - Africa": {{ID: "BBBBBBBBBBB", Title: "Africa", Channel: "Toto - Topic", DurationMs: 296000}},
	}}
	if err := c.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Enqueue(t.Context(), "toto-africa"); err != nil {
		t.Fatal(err)
	}
	// A fetch whose folder went away mid-fetch goes back in the queue.
	j, ok, err := index.NextJob(t.Context(), db, index.JobDownload)
	if !ok || err != nil {
		t.Fatalf("NextJob = %v, %v", ok, err)
	}
	c.fetch(t.Context(), j, drive)
	latest := func() index.Job {
		t.Helper()
		j, _, err := index.LatestJob(t.Context(), db, index.JobDownload, "", "toto-africa")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if j := latest(); j.Status != index.JobQueued || j.Error != folderOffline || j.NotBefore != 0 {
		t.Errorf("fetch into an unplugged folder = %+v, want queued again", j)
	}

	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { c.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()
	time.Sleep(100 * time.Millisecond) // Run's first round, which must not claim it
	// The claim that met the unplugged folder was no try.
	if j := latest(); j.Status != index.JobQueued || j.Attempts != 0 {
		t.Errorf("Run claimed a fetch into an unplugged folder: %+v", j)
	}
	if e := entries(t, c, Query{Q: "africa toto"})["toto-africa"]; e.Status != StatusQueued || e.Error != folderOffline {
		t.Errorf("entry = %+v, want queued, saying the folder is not connected", e)
	}
	if err := os.Mkdir(drive, 0o750); err != nil { // plugged back in
		t.Fatal(err)
	}
	c.Wake()
	for deadline := time.Now().Add(10 * time.Second); latest().Status != index.JobDone; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Run did not fetch once the folder was back")
		}
	}
}

func TestTransient(t *testing.T) {
	if slices.Contains(youTubeBusy, "") {
		t.Fatalf("sources.Explain no longer knows YouTube's rate limit or bot check: %q", youTubeBusy)
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&net.OpError{Op: "dial", Err: errors.New("connection refused")}, true},
		{failure{"Could not reach LRCLIB for the lyrics.", errors.New("lrclib: 503 Service Unavailable")}, true},
		{failure{"Could not reach LRCLIB for the lyrics.", errors.New("lrclib: 429 Too Many Requests")}, true},
		{failure{"Could not reach LRCLIB for the lyrics.", errors.New("lrclib: 404 Not Found")}, false},
		{errors.New("yt-dlp: ERROR: unable to download video data: HTTP Error 429: Too Many Requests"), true},
		{errors.New("yt-dlp: ERROR: [youtube] x: Private video"), false},
		{failure{"Could not save this song into the music folder.", errors.New("disk full")}, false},
	} {
		if got := transient(tc.err); got != tc.want {
			t.Errorf("transient(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// writeAudio writes a stand-in for a downloaded upload and returns its path.
func writeAudio(t *testing.T) string {
	t.Helper()
	audio := filepath.Join(t.TempDir(), "upload.m4a")
	if err := os.WriteFile(audio, []byte("m4a audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	return audio
}

// fakeOnline answers searches from found, looks uploads up in info and serves audio as its
// download, or fails with err without it or for the id fail. With block set, searches hang until
// their context ends.
type fakeOnline struct {
	found   map[string][]sources.Candidate
	info    map[string]sources.Track
	queries []string
	audio   string
	fail    string
	err     error
	block   bool
	forgot  []string
	onAudio func(id string) // runs as a download starts
}

func (f *fakeOnline) Available() bool { return true }

func (f *fakeOnline) Info(_ context.Context, id string) (sources.Track, error) {
	if t, ok := f.info[id]; ok {
		return t, nil
	}
	return sources.Track{}, errors.New("yt-dlp: ERROR: [youtube] " + id + ": Video unavailable")
}

func (f *fakeOnline) Search(ctx context.Context, q string, _ int) ([]sources.Candidate, error) {
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.queries = append(f.queries, q)
	return f.found[q], nil
}

func (f *fakeOnline) Audio(_ context.Context, id string) (string, error) {
	if f.onAudio != nil {
		f.onAudio(id)
	}
	if f.audio == "" || id == f.fail {
		return "", cmp.Or(f.err, errors.New("download blocked"))
	}
	return f.audio, nil
}

func (f *fakeOnline) Forget(id string) { f.forgot = append(f.forgot, id) }

// fakeRecords answers Clusters by title, Record by id and SearchAny with found.
type fakeRecords struct {
	clusters map[string][]lyrics.Cluster
	records  map[string]lyrics.Record
	found    []lyrics.Record
}

func (f *fakeRecords) Clusters(_ context.Context, title, _ string) ([]lyrics.Cluster, error) {
	if c, ok := f.clusters[title]; ok {
		return c, nil
	}
	return nil, lyrics.ErrNoSyncedLyrics
}

func (f *fakeRecords) Record(_ context.Context, id string) (lyrics.Record, error) {
	if r, ok := f.records[id]; ok {
		return r, nil
	}
	return lyrics.Record{}, lyrics.ErrNoSyncedLyrics
}

func (f *fakeRecords) SearchAny(context.Context, string, int) ([]lyrics.Record, error) {
	return f.found, nil
}

// fakeLRCLIB answers searches by track name from answers, with no results for others.
func fakeLRCLIB(t *testing.T, answers map[string]string) *lyrics.LRCLIB {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(cmp.Or(answers[r.URL.Query().Get("track_name")], "[]")))
	}))
	t.Cleanup(srv.Close)
	c := lyrics.NewLRCLIB("test")
	c.BaseURL = srv.URL
	return c
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := index.Open(t.Context(), filepath.Join(t.TempDir(), "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// putSong indexes a song of a second with the given manifest details and, when lyrics is set, a
// lyrics asset.
func putSong(t *testing.T, db *sql.DB, id, title, artist string, caps library.Capabilities, alignment *library.Alignment, lyrics bool) {
	t.Helper()
	m := library.Manifest{ID: id, Title: title, Artist: artist, DurationMs: 1000, Capabilities: caps, Alignment: alignment, Assets: map[string]library.Asset{}}
	if lyrics {
		m.Assets["lyrics"] = library.Asset{Path: "lyrics.json"}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.PutSong(t.Context(), db, index.Song{ID: id, Path: "/music/" + id, Title: title, Artist: artist, Manifest: b}); err != nil {
		t.Fatal(err)
	}
}

// putSaved saves an upload of a song into a folder bundle, as Save Offline does, indexes it and
// returns its id.
func putSaved(t *testing.T, db *sql.DB, title, artist, upload string) string {
	t.Helper()
	path, err := library.SaveBundle(t.Context(), t.TempDir(), title, library.NewSong{
		Title: title, Artist: artist, DurationMs: 1000, Source: sources.WatchURL(upload), Audio: writeAudio(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := library.IndexBundle(t.Context(), db, path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// manifest reads an indexed song's manifest.
func manifest(t *testing.T, db *sql.DB, id string) library.Manifest {
	t.Helper()
	s, err := index.GetSong(t.Context(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	var m library.Manifest
	if err := json.Unmarshal(s.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// entries searches and keys the results by id.
func entries(t *testing.T, c *Catalog, q Query) map[string]Entry {
	t.Helper()
	found, err := c.Search(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Entry{}
	for _, e := range found {
		byID[e.ID] = e
	}
	return byID
}
