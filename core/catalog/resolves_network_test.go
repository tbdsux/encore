//go:build network

package catalog

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/lyrics"
	"github.com/encore-karaoke/encore/core/sources"
)

// TestCatalogResolves checks how every pack entry resolves against the live LRCLIB and YouTube,
// without downloading anything, and writes what it found to testdata/resolves.json (metadata
// only), which TestPickUploadOnRecordedSearches replays. A full pass takes longer than go test's
// default 10 minutes; entries left when time runs short are reported as not checked:
//
//	go test -tags network ./catalog -run TestCatalogResolves -v -timeout 60m
func TestCatalogResolves(t *testing.T) {
	if _, err := exec.LookPath("yt-dlp"); err != nil {
		t.Skip("needs yt-dlp on PATH")
	}
	packs, err := readPacks()
	if err != nil {
		t.Fatal(err)
	}
	var all []resolution
	seen := map[string]bool{}
	for _, p := range packs {
		for _, s := range p.Songs {
			if id := slug(s.Artist, s.Title); !seen[id] {
				seen[id] = true
				all = append(all, resolution{ID: id, Title: s.Title, Artist: s.Artist})
			}
		}
	}
	lrclib := lyrics.NewLRCLIB("test")
	lrclib.Client = &http.Client{Timeout: 30 * time.Second, Transport: throttle(time.Tick(time.Second))}
	online := sources.NewYtDlp(t.TempDir())

	// LRCLIB sees one request a second whatever the workers do; YouTube searches run side by side.
	deadline, timed := t.Deadline()
	work := make(chan int)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range work {
				resolveEntry(t.Context(), lrclib, online, &all[i])
			}
		})
	}
	for i := range all {
		if timed && time.Until(deadline) < 2*time.Minute {
			all[i].Reason = "not checked: out of time"
			continue
		}
		work <- i
	}
	close(work)
	wg.Wait()

	resolved := 0
	for _, r := range all {
		if r.Pick == "" {
			t.Logf("%-50s none: %s", r.ID, r.Reason)
			continue
		}
		resolved++
		t.Logf("%-50s %s on %q, %+d ms, recording %d of %d", r.ID, r.Pick, r.Channel, r.GapMs, r.Cluster+1, len(r.Clusters))
	}
	t.Logf("resolved %d of %d entries (%.1f%%)", resolved, len(all), 100*float64(resolved)/float64(len(all)))
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("testdata", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resolvesFile, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// resolveEntry runs what resolve runs before downloading for one entry, and records it in r.
func resolveEntry(ctx context.Context, lrclib *lyrics.LRCLIB, online *sources.YtDlp, r *resolution) {
	clusters, err := lrclib.Clusters(ctx, r.Title, r.Artist)
	if err != nil {
		r.Reason = err.Error()
		return
	}
	for _, c := range clusters {
		rec := recording{DurationMs: c.DurationMs, Votes: c.Votes}
		for _, l := range c.Records {
			rec.Records = append(rec.Records, lrcRecord{l.ID, l.DurationMs, l.Lines, l.Words != nil})
		}
		r.Clusters = append(r.Clusters, rec)
	}
	r.Searches = map[string][]sources.Candidate{}
	i, ranked, err := pickUpload(clusters, r.Title, r.Artist, func(q string) ([]sources.Candidate, error) {
		found, err := online.Search(ctx, q, 10)
		kept := []sources.Candidate{}
		for _, c := range found {
			kept = append(kept, sources.Candidate{ID: c.ID, Title: redactLyrics(c.Title, r.Title, r.Artist), Channel: c.Channel, DurationMs: c.DurationMs})
		}
		r.Searches[q] = kept
		return found, err
	})
	if err != nil {
		r.Reason = err.Error()
		return
	}
	r.Pick, r.Channel, r.GapMs, r.Cluster = ranked[0].ID, ranked[0].Channel, ranked[0].DurationMs-clusters[i].DurationMs, i
}

// throttle lets one request through per tick: LRCLIB asks clients to go easy on batch lookups.
type throttle <-chan time.Time

func (t throttle) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case <-t:
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	return http.DefaultTransport.RoundTrip(r)
}
