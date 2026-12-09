package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
)

const songID = "01JF8Z5Q4N2V7XK3M9T6R8W0YC"

// manifest has a backing stem, line-timed lyrics and a field this package does not know.
const manifest = `{"schemaVersion":1,"id":"` + songID + `","title":"Song","artist":"Band","durationMs":1000,
	"lyricOffsetMs":0,"duetMode":"solo","singers":[],"futureField":{"kept":[1,2]},
	"capabilities":{"hasThreeStems":true,"hasTwoStems":false,"hasWordSync":false,"hasPitchMap":false,"hasVideo":false,"videoHasBurnedLyrics":false},
	"assets":{"baseAudio":{"path":"audio.opus","mimeType":"audio/ogg","sizeBytes":5,"sha256":"a"},
	          "backing":{"path":"stems/backing.opus","mimeType":"audio/ogg","sizeBytes":4,"sha256":"old"},
	          "lyrics":{"path":"lyrics.json","mimeType":"application/json","sizeBytes":2,"sha256":"old"}},
	"source":{"type":"external_adapter"}}`

// testBundle indexes a folder bundle with manifest and returns the database and the bundle.
func testBundle(t *testing.T) (*sql.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := index.Open(t.Context(), filepath.Join(dir, "encore.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	bundle := filepath.Join(dir, "Song.ksong")
	if err := os.MkdirAll(filepath.Join(bundle, "stems"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"manifest.json": manifest, "audio.opus": "audio", "lyrics.json": "{}", "stems/backing.opus": "old",
	} {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := library.IndexBundle(t.Context(), db, bundle); err != nil {
		t.Fatal(err)
	}
	return db, bundle
}

// fakeWorker writes a stand-in for the AI worker and returns its command. Its health check
// passes unless a file named broken is beside the bundle, and reports the models missing until a
// job has run; a job saves its request beside the bundle and then runs body.
func fakeWorker(t *testing.T, bundle, body string) []string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ai-separator")
	script := "#!/bin/sh\nB='" + bundle + `'
if [ "$1" = --check ]; then
	[ -e "$B/../broken" ] && { echo '{"ok":false,"device":"cpu","modelsMissing":false,"error":"torch is not installed."}'; exit 1; }
	[ -e "$B/../request.json" ] && m=false || m=true
	echo "{\"ok\":true,\"device\":\"mps\",\"modelsMissing\":$m}"; exit 0
fi
[ "$1" = - ] || exit 2
cat > "$B/../request.json"
echo 'loading models' >&2
` + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in for the AI worker
		t.Fatal(err)
	}
	return []string{bin}
}

const writeStems = `for s in instrumental backing lead; do echo $s > "$B/stems/$s.opus"; done; echo '[]' > "$B/lyrics.json"`

func doneJob(assets, extra string) string {
	return `echo '{"id":"x","type":"ai_upgrade","status":"done","songId":"` + songID + `","assets":{` + assets + `}` + extra + `}'`
}

func stem(role, path string) string {
	return `"` + role + `":{"path":"` + path + `","mimeType":"audio/ogg","sizeBytes":1,"sha256":"new"}`
}

func TestRunnerUpgrades(t *testing.T) {
	threeStems := stem("instrumental", "stems/instrumental.opus") + "," + stem("backing", "stems/backing.opus") + "," +
		stem("lead", "stems/lead.opus") + `,"lyrics":{"path":"lyrics.json","mimeType":"application/json","sizeBytes":3,"sha256":"new"}`
	twoStems := stem("instrumental", "stems/instrumental.opus") + "," + stem("lead", "stems/lead.opus")
	tests := []struct {
		name, body, status, err string
		check                   func(t *testing.T, m map[string]any)
	}{
		{
			name: "three stems, word sync and alignment",
			body: writeStems + "\n" + doneJob(threeStems,
				`,"capabilities":{"hasThreeStems":true,"hasTwoStems":false,"hasWordSync":true},"alignment":{"lines":10,"aligned":9}`),
			status: index.JobDone,
			check: func(t *testing.T, m map[string]any) {
				t.Helper()
				assets := m["assets"].(map[string]any)
				for _, role := range []string{"instrumental", "backing", "lead", "lyrics"} {
					if a, _ := assets[role].(map[string]any); a == nil || a["sha256"] != "new" {
						t.Errorf("assets.%s = %v, want the job's", role, assets[role])
					}
				}
				if assets["baseAudio"] == nil {
					t.Error("baseAudio was dropped")
				}
				caps := m["capabilities"].(map[string]any)
				if caps["hasWordSync"] != true || caps["hasThreeStems"] != true || caps["hasPitchMap"] != false {
					t.Errorf("capabilities = %v", caps)
				}
				if a := m["alignment"].(map[string]any); a["lines"] != 10.0 || a["aligned"] != 9.0 {
					t.Errorf("alignment = %v", a)
				}
			},
		},
		{
			name:   "two stems drop backing",
			body:   writeStems + "\n" + doneJob(twoStems, `,"capabilities":{"hasThreeStems":false,"hasTwoStems":true}`),
			status: index.JobDone,
			check: func(t *testing.T, m map[string]any) {
				t.Helper()
				assets, caps := m["assets"].(map[string]any), m["capabilities"].(map[string]any)
				if assets["backing"] != nil || assets["lead"] == nil || assets["lyrics"].(map[string]any)["sha256"] != "old" {
					t.Errorf("assets = %v, want lead without backing and the old lyrics", assets)
				}
				if caps["hasTwoStems"] != true || caps["hasThreeStems"] != false || caps["hasWordSync"] != false {
					t.Errorf("capabilities = %v", caps)
				}
				if m["alignment"] != nil {
					t.Errorf("alignment = %v, want none", m["alignment"])
				}
			},
		},
		{
			name:   "worker failed",
			body:   `echo Traceback >&2; echo '{"id":"x","type":"ai_upgrade","status":"failed","error":"Out of memory."}'; exit 1`,
			status: index.JobFailed, err: "The AI worker failed: Out of memory.",
		},
		{
			name:   "garbage output",
			body:   `echo 'not a job'`,
			status: index.JobFailed, err: "The AI worker gave no result.",
		},
		{
			name:   "asset outside the bundle",
			body:   `echo x > "$B/../outside.opus"` + "\n" + doneJob(stem("lead", "../outside.opus"), ""),
			status: index.JobFailed, err: "The AI worker returned a file that is not in the song's bundle.",
		},
		{
			name:   "asset missing",
			body:   doneJob(stem("lead", "stems/lead.opus"), ""),
			status: index.JobFailed, err: "The AI worker returned a file that is not in the song's bundle.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, bundle := testBundle(t)
			r := NewRunner(db, fakeWorker(t, bundle, tt.body))
			queued, err := r.Enqueue(ctx, songID, false)
			if err != nil {
				t.Fatal(err)
			}
			if !r.next(ctx) {
				t.Fatal("next found no job")
			}
			job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, "")
			if err != nil || job.ID != queued.ID || job.Status != tt.status || job.Error != tt.err {
				t.Fatalf("job = %+v, %v; want %s %q", job, err, tt.status, tt.err)
			}
			var req map[string]string
			b, err := os.ReadFile(filepath.Join(bundle, "..", "request.json"))
			if err != nil || json.Unmarshal(b, &req) != nil || req["id"] != job.ID || req["songId"] != songID || req["bundlePath"] != bundle {
				t.Errorf("request = %s, %v", b, err)
			}
			raw, err := os.ReadFile(filepath.Join(bundle, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			if tt.check == nil {
				if string(raw) != manifest {
					t.Errorf("a failed job changed the manifest:\n%s", raw)
				}
				return
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			if kept, _ := m["futureField"].(map[string]any); kept == nil || len(kept["kept"].([]any)) != 2 {
				t.Errorf("futureField = %v, want it kept", m["futureField"])
			}
			tt.check(t, m)
			song, err := index.GetSong(ctx, db, songID)
			if err != nil || !bytes.Contains(song.Manifest, []byte(`"stems/lead.opus"`)) {
				t.Errorf("indexed manifest = %s, %v; want the merged one", song.Manifest, err)
			}
		})
	}
}

func TestRunnerSkipsAllButFolderBundles(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	loose := filepath.Join(filepath.Dir(bundle), "Loose.mp3")
	if err := os.WriteFile(loose, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	const looseID = "01JF8Z5Q4N2V7XK3M9T6R8W0YD"
	if err := index.PutSong(ctx, db, index.Song{ID: looseID, Path: loose, Title: "Loose", Artist: "Band", Manifest: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(db, fakeWorker(t, bundle, `touch "$B/../ran"`))
	for _, id := range []string{looseID, "01JF8Z5Q4N2V7XK3M9T6R8W0YE"} { // a loose file, a song that is gone
		if _, err := r.Enqueue(ctx, id, false); err != nil {
			t.Fatal(err)
		}
		r.next(ctx)
	}
	for id, want := range map[string]string{
		looseID:                      "Only .ksong folder bundles can be upgraded.",
		"01JF8Z5Q4N2V7XK3M9T6R8W0YE": "This song is no longer in the library.",
	} {
		if job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, id, ""); err != nil || job.Status != index.JobFailed || job.Error != want {
			t.Errorf("job for %s = %+v, %v; want failed %q", id, job, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(bundle), "ran")); err == nil {
		t.Error("the worker ran on a song that is not a folder bundle")
	}
	zip := filepath.Join(filepath.Dir(bundle), "Zip.ksong")
	if err := os.WriteFile(zip, []byte("PK"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{bundle: true, zip: false, loose: false, filepath.Dir(bundle): false} {
		if got := Upgradable(path); got != want {
			t.Errorf("Upgradable(%s) = %v, want %v", path, got, want)
		}
	}
}

func TestEnqueueNowGoesFirst(t *testing.T) {
	ctx := t.Context()
	db, _ := testBundle(t)
	r := NewRunner(db, nil)
	if _, err := r.Enqueue(ctx, "later", false); err != nil {
		t.Fatal(err)
	}
	now, err := r.Enqueue(ctx, "now", true)
	if err != nil {
		t.Fatal(err)
	}
	if job, ok, err := index.NextJob(ctx, db, index.JobUpgrade); err != nil || !ok || job.ID != now.ID {
		t.Errorf("next = %+v, %v, %v; want the upgrade-now job %s", job, ok, err, now.ID)
	}
	select {
	case <-r.wake:
	default:
		t.Error("Enqueue did not wake the runner")
	}
}

func TestRunRequeuesAndWakes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	db, bundle := testBundle(t)
	r := NewRunner(db, fakeWorker(t, bundle, writeStems+"\n"+doneJob(stem("lead", "stems/lead.opus"), "")))
	crashed, err := r.Enqueue(ctx, songID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.NextJob(ctx, db, index.JobUpgrade); err != nil { // left running by a crash
		t.Fatal(err)
	}
	<-r.wake
	if err := index.RequeueRunning(ctx, db); err != nil { // as the server does at startup
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { r.Run(ctx); close(stopped) }()
	waitDone := func(id string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, ""); err == nil && job.ID == id && job.Status == index.JobDone {
				return
			}
		}
		t.Fatalf("job %s never finished", id)
	}
	waitDone(crashed.ID)
	again, err := r.Enqueue(ctx, songID, true)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(again.ID)
	cancel()
	<-stopped
}

func TestCappedOutput(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = w.Write(make([]byte, 2*maxOutput))
		_ = w.Close()
	}()
	c := &capped{n: maxOutput}
	if n, err := io.Copy(c, r); err != nil || n != 2*maxOutput || c.buf.Len() != maxOutput {
		t.Errorf("copied %d, %v; kept %d bytes, want %d", n, err, c.buf.Len(), maxOutput)
	}
}

func TestLineLog(t *testing.T) {
	l := &lineLog{job: "ai-1"}
	for _, s := range []string{"loading\n", "\r 10%", "\r100%\r\n", "half a ", "line"} {
		_, _ = l.Write([]byte(s))
	}
	if l.last != "100%" || string(l.buf) != "half a line" {
		t.Errorf("last = %q, rest = %q", l.last, l.buf)
	}
	_, _ = l.Write([]byte(strings.Repeat("=", 2*maxLogLine)))
	if len(l.buf) != maxLogLine {
		t.Errorf("an endless line kept %d bytes, want %d", len(l.buf), maxLogLine)
	}
}

func TestRunWaitsForAHealthyWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	db, bundle := testBundle(t)
	broken := filepath.Join(filepath.Dir(bundle), "broken")
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(db, fakeWorker(t, bundle, writeStems+"\n"+doneJob(stem("lead", "stems/lead.opus"), "")))
	if s := r.Status(); s.State != StateChecking {
		t.Errorf("before Run: %+v, want checking", s)
	}
	queued, err := r.Enqueue(ctx, songID, false)
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { r.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("never %s: %+v", what, r.Status())
			}
		}
	}
	waitFor("broken", func() bool { return r.Status().State == StateBroken })
	if s := r.Status(); s.Error != "torch is not installed." || s.Device != "cpu" {
		t.Errorf("broken = %+v, want the check's error", s)
	}
	if job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, ""); err != nil || job.Status != index.JobQueued {
		t.Errorf("job while broken = %+v, %v; want it queued", job, err)
	}

	if err := os.Remove(broken); err != nil { // fixed: the next Enqueue checks again
		t.Fatal(err)
	}
	r.mu.Lock()
	r.checked = time.Now().Add(-recheckOnEnqueue)
	r.mu.Unlock()
	if _, err := r.Enqueue(ctx, songID, false); err != nil {
		t.Fatal(err)
	}
	waitFor("ran the job", func() bool {
		job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, "")
		return err == nil && job.ID == queued.ID && job.Status == index.JobDone
	})
	// The job downloaded the models: a check after it says so.
	waitFor("found the models", func() bool { return r.Status() == Status{State: StateReady, Device: "mps"} })
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	script := func(name, body string) []string {
		bin := filepath.Join(dir, name)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // a test stand-in for the AI worker
			t.Fatal(err)
		}
		return []string{bin}
	}
	for _, tc := range []struct {
		name    string
		command []string
		want    Status
	}{
		{
			"ready", script("ready", `[ "$1" = --check ] && echo 'loading' && echo '{"ok":true,"device":"cuda","modelsMissing":false}'`),
			Status{State: StateReady, Device: "cuda"},
		},
		{
			"leading arguments kept", append(script("args", `[ "$1 $2" = "--flag --check" ] && echo '{"ok":true,"device":"cpu"}'`), "--flag"),
			Status{State: StateReady, Device: "cpu"},
		},
		{
			"failed", script("failed", `echo '{"ok":false,"device":"cpu","modelsMissing":true,"error":"ffmpeg has no libopus."}'; exit 1`),
			Status{State: StateBroken, Device: "cpu", ModelsMissing: true, Error: "ffmpeg has no libopus."},
		},
		{
			"crashed", script("crashed", `echo 'ModuleNotFoundError: torch' >&2; exit 1`),
			Status{State: StateBroken, Error: "The AI worker's check failed: ModuleNotFoundError: torch"},
		},
		{
			"garbage", script("garbage", `echo 'usage: ai-separator request'`),
			Status{State: StateBroken, Error: "The AI worker's check gave no result."},
		},
		{"missing", []string{filepath.Join(dir, "missing")}, Status{State: StateBroken, Error: "Could not start the AI worker."}},
		{"no command", nil, Status{State: StateBroken, Error: "No AI worker command is set."}},
	} {
		r := NewRunner(nil, tc.command)
		r.check(t.Context())
		if got := r.Status(); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	var off *Runner
	off.Wake()
	if s := off.Status(); s.State != StateOff || off.Cancel("ai-1") {
		t.Errorf("nil runner: %+v, want off", s)
	}
}

// waitsFor fails the test unless the song's latest job is queued again with msg, to run about wait
// from now.
func waitsFor(t *testing.T, db *sql.DB, id, msg string, wait time.Duration) {
	t.Helper()
	job, _, err := index.LatestJob(t.Context(), db, index.JobUpgrade, id, "")
	until := time.Until(time.Unix(0, job.NotBefore))
	if err != nil || job.Status != index.JobQueued || job.Error != msg || until > wait || until < wait-time.Minute/2 {
		t.Errorf("job = %+v (runs in %s), %v; want queued %q, to run in %s", job, until, err, msg, wait)
	}
}

func TestWorkerFaultsWait(t *testing.T) {
	for _, tt := range []struct {
		name, body, msg string
		worker          Status
	}{
		{
			name: "rejected request", body: `echo 'ai-separator: invalid job request: bad id' >&2; exit 2`,
			msg:    "The AI worker failed: ai-separator: invalid job request: bad id",
			worker: Status{State: StateBroken, Device: "mps", Error: "The AI worker failed: ai-separator: invalid job request: bad id"},
		},
		{
			name: "check fails after the job",
			body: `touch "$B/../broken"; echo '{"id":"x","type":"ai_upgrade","status":"failed","error":"Out of memory."}'; exit 1`,
			msg:  "The AI worker failed: Out of memory.", worker: Status{State: StateBroken, Device: "cpu", Error: "torch is not installed."},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, bundle := testBundle(t)
			r := NewRunner(db, fakeWorker(t, bundle, tt.body))
			if r.check(ctx); r.Status().State != StateReady {
				t.Fatalf("check: %+v", r.Status())
			}
			if _, err := r.Enqueue(ctx, songID, false); err != nil {
				t.Fatal(err)
			}
			if !r.next(ctx) {
				t.Fatal("next found no job")
			}
			waitsFor(t, db, songID, tt.msg, time.Minute)
			if s := r.Status(); s != tt.worker {
				t.Errorf("worker = %+v, want %+v", s, tt.worker)
			}
		})
	}
}

func TestSignalRequeuesOnce(t *testing.T) {
	for name, body := range map[string]string{
		"worker":   "kill -KILL $$",
		"launcher": `sh -c 'kill -KILL $$'; exit $?`, // as uv run reports its child's kill: exit 137
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, bundle := testBundle(t)
			r := NewRunner(db, fakeWorker(t, bundle, body))
			if _, err := r.Enqueue(ctx, songID, false); err != nil {
				t.Fatal(err)
			}
			// Earlier waits (e.g. for an unplugged drive) are not kills.
			if _, err := db.ExecContext(ctx, `UPDATE jobs SET attempts = 2`); err != nil {
				t.Fatal(err)
			}
			r.next(ctx)
			waitsFor(t, db, songID, stoppedMsg, 15*time.Minute)
			if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = 0`); err != nil { // due now
				t.Fatal(err)
			}
			r.next(ctx)
			if job, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, ""); err != nil || job.Status != index.JobFailed || job.Error != stoppedMsg {
				t.Errorf("second kill: job = %+v, %v; want failed %q", job, err, stoppedMsg)
			}
			if s := r.Status(); s.State == StateBroken {
				t.Errorf("worker = %+v, a kill is not the worker's fault", s)
			}
		})
	}
}

func TestMissingWorkerFailsNoJob(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	command := fakeWorker(t, bundle, writeStems)
	r := NewRunner(db, command)
	r.check(ctx)
	if err := os.Remove(command[0]); err != nil { // the worker goes away after its check passed
		t.Fatal(err)
	}
	ids := []string{songID, "01JF8Z5Q4N2V7XK3M9T6R8W0YD", "01JF8Z5Q4N2V7XK3M9T6R8W0YE", "01JF8Z5Q4N2V7XK3M9T6R8W0YF"}
	for _, id := range ids {
		if _, err := r.Enqueue(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	for claimed := true; claimed && r.Status().State == StateReady; { // as Run claims jobs
		claimed = r.next(ctx)
	}
	if s := r.Status(); s.State != StateBroken || s.Error != "Could not start the AI worker." {
		t.Errorf("worker = %+v, want broken", s)
	}
	waitsFor(t, db, songID, "Could not start the AI worker.", time.Minute)
	jobs, err := index.ListJobs(ctx, db, 10)
	if err != nil || len(jobs) != len(ids) {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}
	for _, j := range jobs[:len(ids)-1] { // newest first: the first song's job is last
		if j.Status != index.JobQueued || j.Attempts != 0 {
			t.Errorf("job = %+v, want it queued and never tried", j)
		}
	}
}

func TestMissingFolderWaits(t *testing.T) {
	for name, empty := range map[string]bool{"gone": false, "empty mount point": true} { // as Linux leaves it
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			db, bundle := testBundle(t)
			const id = "01JF8Z5Q4N2V7XK3M9T6R8W0YD"
			drive := filepath.Join(t.TempDir(), "Drive")
			if empty {
				if err := os.Mkdir(drive, 0o750); err != nil {
					t.Fatal(err)
				}
			}
			unplugged := filepath.Join(drive, "Song.ksong")
			if err := index.PutSong(ctx, db, index.Song{ID: id, Path: unplugged, Title: "Song", Artist: "Band", Manifest: []byte("{}")}); err != nil {
				t.Fatal(err)
			}
			r := NewRunner(db, fakeWorker(t, bundle, `touch "$B/../ran"`))
			if _, err := r.Enqueue(ctx, id, false); err != nil {
				t.Fatal(err)
			}
			for _, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
				if !r.next(ctx) {
					t.Fatal("next found no job")
				}
				waitsFor(t, db, id, "Music folder not connected.", wait)
				if _, err := db.ExecContext(ctx, `UPDATE jobs SET not_before = 0`); err != nil { // due now
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(bundle), "ran")); err == nil {
				t.Error("the worker ran on a song whose folder is gone")
			}
			if s := r.Status(); s.State == StateBroken {
				t.Errorf("worker = %+v, a missing folder is not the worker's fault", s)
			}
		})
	}
}

// manifestOf reads a bundle's manifest.json.
func manifestOf(t *testing.T, bundle string) library.Manifest {
	t.Helper()
	var m library.Manifest
	b, err := os.ReadFile(filepath.Join(bundle, "manifest.json"))
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatalf("manifest.json = %s, %v", b, err)
	}
	return m
}

// TestMergeContract merges the done Job the worker's contract fixture holds, then a two-stem
// result over the three stems it left, before and after that result wrote over them.
func TestMergeContract(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	if _, err := library.UpdateManifest(ctx, db, songID, map[string]any{"reviewed": true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "packages", "protocol", "testdata", "ai-upgrade-done.json"))
	if err != nil {
		t.Fatal(err)
	}
	var done result
	if err := json.Unmarshal(b, &done); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"lyrics.json": `{"timingGranularity": "word"}`} // the fixture's sha256s are of these
	for _, s := range stems {
		files["stems/"+s+".opus"] = s
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := merge(bundle, done); err != nil {
		t.Fatal(err)
	}
	m := manifestOf(t, bundle)
	for _, role := range append([]string{"lyrics"}, stems...) {
		if m.Assets[role].SHA256 != sha256Of(done.Assets[role]) {
			t.Errorf("assets.%s = %+v, want the job's", role, m.Assets[role])
		}
	}
	if !m.Capabilities.HasThreeStems || !m.Capabilities.HasWordSync || m.Alignment == nil ||
		*m.Alignment != (library.Alignment{Lines: 34, Aligned: 31, ShiftMs: -1400}) || m.Warnings != nil || m.Reviewed {
		t.Errorf("merged manifest = %+v, want the job's alignment, no warnings and reviewed cleared by the new lyrics", m)
	}
	if _, err := library.IndexBundle(ctx, db, bundle); err != nil {
		t.Errorf("the merged manifest does not index: %v", err)
	}

	two := result{
		Status:       index.JobDone,
		Assets:       map[string]json.RawMessage{"instrumental": done.Assets["instrumental"], "lead": done.Assets["lead"]},
		Capabilities: map[string]bool{"hasThreeStems": false, "hasTwoStems": true},
		Warnings:     []string{splitFailed + "; this song has two stems."},
	}
	if err := merge(bundle, two); err != nil {
		t.Fatal(err)
	}
	if m := manifestOf(t, bundle); m.Assets["backing"].Path == "" || !m.Capabilities.HasThreeStems || m.Capabilities.HasTwoStems ||
		len(m.Warnings) != 1 || m.Warnings[0] != keptStems {
		t.Errorf("two stems over three intact ones: %+v, want the three kept and a warning", m)
	}
	if err := os.WriteFile(filepath.Join(bundle, "stems", "lead.opus"), []byte("all vocals"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := merge(bundle, two); err != nil {
		t.Fatal(err)
	}
	if m := manifestOf(t, bundle); m.Assets["backing"].Path != "" || m.Capabilities.HasThreeStems || !m.Capabilities.HasTwoStems ||
		len(m.Warnings) != 1 || m.Warnings[0] != two.Warnings[0] {
		t.Errorf("two stems written over three: %+v, want two stems and the job's warning", m)
	}
}

func TestResyncClearsTheNudge(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	three := stem("instrumental", "stems/instrumental.opus") + "," + stem("backing", "stems/backing.opus") + "," + stem("lead", "stems/lead.opus")
	aligned := writeStems + "\n" + doneJob(three, `,"capabilities":{"hasThreeStems":true},"alignment":{"lines":2,"aligned":2,"shiftMs":-200}`)
	request := func() map[string]any {
		t.Helper()
		var req map[string]any
		b, err := os.ReadFile(filepath.Join(bundle, "..", "request.json"))
		if err != nil || json.Unmarshal(b, &req) != nil {
			t.Fatalf("request = %s, %v", b, err)
		}
		return req
	}
	nudges := func() (indexed, saved int) {
		t.Helper()
		var m library.Manifest
		s, err := index.GetSong(ctx, db, songID)
		if err != nil || json.Unmarshal(s.Manifest, &m) != nil {
			t.Fatalf("indexed manifest = %s, %v", s.Manifest, err)
		}
		return m.LyricOffsetMs, manifestOf(t, bundle).LyricOffsetMs
	}

	r := NewRunner(db, fakeWorker(t, bundle, aligned))
	if _, err := r.Enqueue(ctx, songID, false); err != nil || !r.next(ctx) {
		t.Fatalf("first upgrade: %v", err)
	}
	if req := request(); req["alignOnly"] != nil || req["lyricOffsetMs"] != nil {
		t.Errorf("first upgrade request = %v, want a split without a nudge", req)
	}
	// The source the worker aligns from, timed as LRCLIB has it.
	writeSource(t, bundle)
	offset := int64(-1500)
	job, err := r.EnqueueResync(ctx, songID, &offset)
	if err != nil || job.Priority == 0 {
		t.Fatalf("EnqueueResync = %+v, %v; want a job at the front", job, err)
	}
	if indexed, saved := nudges(); indexed != -1500 || saved != -1500 {
		t.Errorf("queued nudge = %d in the index, %d in the bundle; want -1500 in both", indexed, saved)
	}
	if !r.next(ctx) {
		t.Fatal("next found no job")
	}
	if req := request(); req["alignOnly"] != true || req["lyricOffsetMs"] != -1500.0 {
		t.Errorf("re-sync request = %v, want align-only with the nudge", req)
	}
	if indexed, saved := nudges(); indexed != 0 || saved != 0 {
		t.Errorf("nudge after the re-sync = %d in the index, %d in the bundle; want 0 in both", indexed, saved)
	}
	if a := manifestOf(t, bundle).Alignment; a == nil || a.ShiftMs != -200 {
		t.Errorf("alignment = %+v, want the job's shift", a)
	}
	// The nudge cleared is in the source now, so the next re-sync keeps it.
	if got := readSource(t, bundle); got != nudgedSource {
		t.Errorf("source after the re-sync = %s, want it moved by the nudge", got)
	}

	r = NewRunner(db, fakeWorker(t, bundle, writeStems+"\n"+doneJob(three, ""))) // no line aligned
	offset = 700
	if _, err := r.EnqueueResync(ctx, songID, &offset); err != nil || !r.next(ctx) {
		t.Fatalf("second re-sync: %v", err)
	}
	if indexed, saved := nudges(); indexed != 700 || saved != 700 {
		t.Errorf("nudge after a re-sync that aligned nothing = %d, %d; want it kept", indexed, saved)
	}
	if got := readSource(t, bundle); got != nudgedSource {
		t.Errorf("source after a re-sync that aligned nothing = %s, want it as it was", got)
	}
}

// A job says whether it re-syncs: from the song's stems when it is queued, then from what the
// runner sends the worker when it claims it.
func TestJobsSayWhetherTheyResync(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	var three []string
	for _, s := range stems { // the sha256 of what writeStems writes, so the worker would reuse them
		three = append(three, fmt.Sprintf(`"%s":{"path":"stems/%[1]s.opus","mimeType":"audio/ogg","sizeBytes":1,"sha256":"%x"}`, s, sha256.Sum256([]byte(s+"\n"))))
	}
	r := NewRunner(db, fakeWorker(t, bundle, writeStems+"\n"+doneJob(strings.Join(three, ","), `,"capabilities":{"hasThreeStems":true}`)))
	stored := func() bool {
		t.Helper()
		j, ok, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, "")
		if err != nil || !ok {
			t.Fatalf("LatestJob = %v, %v", ok, err)
		}
		return j.AlignOnly
	}

	split, err := r.Enqueue(ctx, songID, false)
	if err != nil || split.AlignOnly || stored() {
		t.Fatalf("Enqueue without a lead stem = %+v, %v; want a split", split, err)
	}
	// Marked a re-sync, as if the song lost its stems after it was queued: the claim corrects it.
	if err := index.SetAlignOnly(ctx, db, split.ID, true); err != nil || !stored() {
		t.Fatalf("SetAlignOnly(true) did not mark the job: %v", err)
	}
	if !r.next(ctx) || stored() {
		t.Error("a claimed split is still marked a re-sync")
	}
	resync, err := r.EnqueueResync(ctx, songID, nil)
	if err != nil || !resync.AlignOnly || !stored() {
		t.Fatalf("EnqueueResync with the stems = %+v, %v; want a re-sync", resync, err)
	}
	if !r.next(ctx) || !stored() {
		t.Error("a claimed re-sync is no longer marked one")
	}
	lead := filepath.Join(bundle, "stems", "lead.opus")
	for name, tamper := range map[string]func() error{
		"missing": func() error { return os.Remove(lead) },
		"changed": func() error { return os.WriteFile(lead, []byte("all vocals"), 0o600) },
	} {
		if err := tamper(); err != nil {
			t.Fatal(err)
		}
		// The manifest still lists the stem, but the worker splits again (cli.py kept_stems).
		if _, err := r.EnqueueResync(ctx, songID, nil); err != nil || !r.next(ctx) || stored() {
			t.Errorf("a re-sync of a song whose lead stem is %s is still marked one after its claim: %v", name, err)
		}
	}
	two := manifestOf(t, bundle).Assets
	delete(two, "backing")
	if !kept(bundle, two) {
		t.Error("kept(instrumental and lead, both intact) = false; the worker reuses two stems too")
	}
}

// A re-sync needs both stems the worker aligns against; either alone means a full split.
func TestAlignOnly(t *testing.T) {
	for _, tc := range []struct {
		stems []string
		want  bool
	}{
		{nil, false},
		{[]string{"instrumental"}, false},
		{[]string{"lead"}, false},
		{[]string{"instrumental", "backing"}, false},
		{[]string{"instrumental", "lead"}, true},
		{[]string{"instrumental", "backing", "lead"}, true},
	} {
		m := library.Manifest{Assets: map[string]library.Asset{"baseAudio": {}}}
		for _, s := range tc.stems {
			m.Assets[s] = library.Asset{}
		}
		if got := alignOnly(m); got != tc.want {
			t.Errorf("alignOnly(%v) = %v, want %v", tc.stems, got, tc.want)
		}
	}
}

// source is line-timed source lyrics with a field this package does not know; nudgedSource is it
// moved by -1500 ms, clamped at 0.
const (
	source       = `{"formatVersion":1,"timingGranularity":"line","lines":[{"id":"l1","startMs":1000,"endMs":3000,"text":"tin roofs","futureField":1},{"id":"l2","startMs":4000,"endMs":5000,"text":"hum"}]}`
	nudgedSource = `{"formatVersion":1,"lines":[{"endMs":1500,"futureField":1,"id":"l1","startMs":0,"text":"tin roofs"},{"endMs":3500,"id":"l2","startMs":2500,"text":"hum"}],"timingGranularity":"line"}`
)

func writeSource(t *testing.T, bundle string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bundle, library.LineLyrics), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readSource(t *testing.T, bundle string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(bundle, library.LineLyrics))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
