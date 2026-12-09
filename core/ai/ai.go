package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/encore-karaoke/encore/core/index"
	"github.com/encore-karaoke/encore/core/library"
)

// Runner runs ai_upgrade jobs one at a time with the AI worker CLI (workers/ai-separator).
type Runner struct {
	DB *sql.DB
	// Command is the worker program and leading arguments, as FindWorker returns them: a job runs
	// it with "-" and its request on stdin, a health check with "--check".
	Command []string
	wake    chan struct{}

	mu      sync.Mutex
	status  Status
	checked time.Time          // when the last health check ended
	jobID   string             // the job being run, if any
	stop    context.CancelFunc // stops it
}

// NewRunner returns a runner for the worker command; start it with Run.
func NewRunner(db *sql.DB, command []string) *Runner {
	return &Runner{DB: db, Command: command, wake: make(chan struct{}, 1), status: Status{State: StateChecking}}
}

const (
	// pollEvery is how often Run looks for queued jobs without being woken.
	pollEvery = 30 * time.Second
	// checkTimeout bounds a health check, which imports torch and lists ffmpeg's encoders.
	checkTimeout = 2 * time.Minute
	// recheckEvery and recheckOnEnqueue space out health checks while the worker is broken.
	recheckEvery     = 10 * time.Minute
	recheckOnEnqueue = time.Minute
	// jobTimeout bounds one job: on a CPU alone the worker takes about half an hour per song.
	jobTimeout = 2 * time.Hour
	// maxOutput bounds what is kept of the worker's stdout, which holds one Job.
	maxOutput = 1 << 20
	// maxLogLine bounds a stderr line kept while it is written, e.g. a progress bar redrawn with \r.
	maxLogLine = 4096
	// stoppedMsg reports a worker killed by a signal Encore did not send, most often the OS out of memory.
	stoppedMsg = "The AI worker stopped unexpectedly (out of memory?)."
)

// waits are how long a job that could not run waits before its next try, by its attempts.
var waits = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// stems are the manifest asset roles of the separated stems.
var stems = []string{"instrumental", "backing", "lead"}

// Upgradable reports whether the song at path can be upgraded: the worker writes its stems into
// a .ksong folder bundle.
// shortcut: zip bundles and loose files are not upgraded; unpack them into a folder bundle first
// when users ask for it.
func Upgradable(path string) bool { return library.IsFolderBundle(path) }

// Enqueue queues an ai_upgrade for a song (at the front when now is true) and wakes the runner.
// A song that has its stems already is only aligned again (a re-sync).
func (r *Runner) Enqueue(ctx context.Context, songID string, now bool) (index.Job, error) {
	j := index.Job{Type: index.JobUpgrade, SongID: songID}
	// Only a label until the job runs, which decides again: a missing song fails it then.
	var m library.Manifest
	if s, err := index.GetSong(ctx, r.DB, songID); err == nil && json.Unmarshal(s.Manifest, &m) == nil {
		j.AlignOnly = alignOnly(m)
	}
	if now {
		j.Priority = int(time.Now().Unix()) // the latest Upgrade Now is the song the host waits for
	}
	job, err := index.AddJob(ctx, r.DB, j)
	if err == nil {
		r.Wake()
	}
	return job, err
}

// alignOnly reports whether a song with manifest m has the stems a re-sync reuses, so its
// ai_upgrade only aligns the lyrics again.
func alignOnly(m library.Manifest) bool {
	_, instrumental := m.Assets["instrumental"]
	_, lead := m.Assets["lead"]
	return instrumental && lead
}

// EnqueueResync queues an align-only ai_upgrade for a song at the front, first saving offset,
// when set, as its lyric nudge (library.SetLyricOffset). A song without stems gets them too.
func (r *Runner) EnqueueResync(ctx context.Context, songID string, offset *int64) (index.Job, error) {
	if offset != nil {
		if _, err := library.SetLyricOffset(ctx, r.DB, songID, *offset); err != nil {
			return index.Job{}, err
		}
	}
	return r.Enqueue(ctx, songID, true)
}

// Wake makes Run look for queued jobs now, e.g. after failed ones were queued again. A nil Runner
// does nothing.
func (r *Runner) Wake() {
	if r == nil {
		return
	}
	select {
	case r.wake <- struct{}{}:
	default: // already woken
	}
}

// Cancel stops the job Run is running, its worker's whole process tree included, when it has the
// given id, and reports whether it was. Mark the job cancelled first (index.CancelJob): Run leaves
// a row that is no longer running as it is, and does not start a job cancelled as it claimed it.
// A nil Runner cancels nothing.
func (r *Runner) Cancel(jobID string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop == nil || r.jobID != jobID {
		return false
	}
	r.stop()
	return true
}

// Run checks the worker's health, then processes jobs until ctx is done. While the worker is
// broken jobs stay queued, and it checks again every recheckEvery, or on an Enqueue at most every
// recheckOnEnqueue. A job that fails through no fault of its song (the worker would not run it, or
// the song's folder is gone) waits and is tried again later. A job it is running when ctx is done
// goes back in the queue, the claim not counted; call index.RequeueRunning once at startup,
// before any job loop runs, to queue one a crash left running.
// shortcut: jobs run as soon as they are queued, even while a song plays or a party room is open;
// pause them then (the Smart Idle Queue, PATCH /jobs/ai/policy) once they hurt playback.
func (r *Runner) Run(ctx context.Context) {
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	r.check(ctx)
	for {
		if r.Status().State == StateReady && r.next(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
			r.recheck(ctx, recheckOnEnqueue)
		case <-tick.C:
			r.recheck(ctx, recheckEvery)
		}
	}
}

// recheck checks the worker's health again when it is broken and the last check ended at least
// gap ago.
func (r *Runner) recheck(ctx context.Context, gap time.Duration) {
	r.mu.Lock()
	due := r.status.State == StateBroken && time.Since(r.checked) >= gap
	r.mu.Unlock()
	if due {
		r.check(ctx)
	}
}

// check runs the worker's health check (workers/ai-separator/README.md, "--check") and records
// what it found for Status.
func (r *Runner) check(ctx context.Context) {
	s := Status{State: StateBroken}
	if len(r.Command) == 0 {
		s.Error = "No AI worker command is set."
	} else {
		checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		var res struct {
			OK            bool   `json:"ok"`
			Device        string `json:"device"`
			ModelsMissing bool   `json:"modelsMissing"`
			Error         string `json:"error"`
		}
		parsed, last, err := r.run(checkCtx, "check", "--check", nil, &res)
		if ctx.Err() != nil {
			return // stopping
		}
		s.Device, s.ModelsMissing = res.Device, res.ModelsMissing
		var exit *exec.ExitError
		switch {
		case errors.Is(checkCtx.Err(), context.DeadlineExceeded):
			s.Error = "The AI worker's check took longer than two minutes."
		case err == nil && parsed && res.OK:
			s.State = StateReady
		case parsed && res.Error != "":
			s.Error = res.Error
		case err != nil && !errors.As(err, &exit):
			s.Error = "Could not start the AI worker."
		case err != nil && last != "":
			s.Error = "The AI worker's check failed: " + last
		default:
			s.Error = "The AI worker's check gave no result."
		}
	}
	r.mu.Lock()
	r.status, r.checked = s, time.Now()
	r.mu.Unlock()
	slog.Info("ai worker check", "state", s.State, "device", s.Device, "modelsMissing", s.ModelsMissing, "error", s.Error)
}

// failure is a job error worded for the user; other errors are logged and reported generically.
type failure string

func (f failure) Error() string { return string(f) }

// waiting is a job error that is not the song's fault, worded for the user: the job is queued
// again for later (waits) instead of failing, and the error says why it waits.
type waiting string

func (w waiting) Error() string { return string(w) }

// next runs the next queued job, if any, and reports whether there was one.
func (r *Runner) next(ctx context.Context) bool {
	job, ok, err := index.NextJob(ctx, r.DB, index.JobUpgrade)
	if err != nil && ctx.Err() == nil {
		slog.Error("ai: next job", "err", err)
	}
	if !ok {
		return false
	}
	slog.Info("ai upgrade", "job", job.ID, "song", job.SongID)
	jobCtx, stop := context.WithCancel(ctx)
	defer stop()
	r.mu.Lock()
	r.jobID, r.stop = job.ID, stop
	r.mu.Unlock()
	ran := r.claimed(ctx, job) // a cancel between NextJob and here found no job to stop
	if ran {
		err = r.upgrade(jobCtx, job)
	}
	r.mu.Lock()
	r.jobID, r.stop = "", nil
	r.mu.Unlock()
	if ctx.Err() != nil { // stopping, e.g. Encore quits: not a crash, so it does not count as one
		stopCtx := context.WithoutCancel(ctx)
		if ran && err == nil {
			err = index.FinishJob(stopCtx, r.DB, job.ID, index.JobDone, "", "")
		} else {
			err = index.Release(stopCtx, r.DB, job.ID, "") // a cancelled row stays cancelled
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.Error("ai: put back job", "job", job.ID, "err", err)
		}
		return false
	}
	if !r.claimed(ctx, job) {
		slog.Info("ai upgrade cancelled", "job", job.ID, "song", job.SongID)
		return true
	}
	if w, ok := errors.AsType[waiting](err); ok {
		at := time.Now().Add(waits[min(max(job.Attempts, 1), len(waits))-1])
		slog.Warn("ai upgrade waits", "job", job.ID, "song", job.SongID, "until", at, "reason", string(w))
		if err := index.Requeue(ctx, r.DB, job.ID, at, string(w), w == stoppedMsg); err != nil {
			slog.Error("ai: requeue job", "job", job.ID, "err", err)
		}
		return true
	}
	status, msg := index.JobDone, ""
	if err != nil {
		status, msg = index.JobFailed, "Could not save the stems into the song."
		if f, ok := errors.AsType[failure](err); ok {
			msg = string(f)
		}
		slog.Warn("ai upgrade failed", "job", job.ID, "song", job.SongID, "err", err)
	}
	if err := index.FinishJob(ctx, r.DB, job.ID, status, msg, ""); err != nil {
		slog.Error("ai: finish job", "job", job.ID, "err", err)
	}
	if err == nil && r.Status().ModelsMissing {
		r.check(ctx) // the job downloaded the models it used; a song without lyrics skips one
	}
	return true
}

// claimed reports whether the job's row is still running, i.e. not cancelled meanwhile.
// FinishJob also leaves a cancelled row alone, for a cancel landing after this check.
func (r *Runner) claimed(ctx context.Context, job index.Job) bool {
	j, ok, err := index.ActiveJob(ctx, r.DB, index.JobUpgrade, job.SongID, "")
	if err != nil {
		slog.Error("ai: job state", "job", job.ID, "err", err)
		return true // end it as usual rather than leave it running
	}
	return ok && j.ID == job.ID && j.Status == index.JobRunning
}

// upgrade runs the worker on a job's song, merges what it wrote into the bundle's manifest and
// indexes the bundle again.
func (r *Runner) upgrade(ctx context.Context, job index.Job) (err error) {
	song, err := index.GetSong(ctx, r.DB, job.SongID)
	if errors.Is(err, sql.ErrNoRows) {
		return failure("This song is no longer in the library.")
	}
	if err != nil {
		return err
	}
	defer func() { // the song's drive is unplugged, before the job or during it: wait for it
		if err != nil && !library.Reachable(context.WithoutCancel(ctx), r.DB, filepath.Dir(song.Path)) {
			err = waiting("Music folder not connected.")
		}
	}()
	if !Upgradable(song.Path) {
		return failure("Only .ksong folder bundles can be upgraded.")
	}
	var m library.Manifest
	if err := json.Unmarshal(song.Manifest, &m); err != nil {
		return err
	}
	abs, err := filepath.Abs(song.Path)
	if err != nil {
		return err
	}
	req := request{ID: job.ID, SongID: job.SongID, BundlePath: abs, LyricOffsetMs: int64(m.LyricOffsetMs), AlignOnly: alignOnly(m)}
	// What the worker will do: it splits again when a stem file is gone or changed, alignOnly or not.
	if err := index.SetAlignOnly(ctx, r.DB, job.ID, req.AlignOnly && kept(song.Path, m.Assets)); err != nil {
		return err
	}
	res, err := r.work(ctx, job, req)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx) // the worker has changed the bundle: a cancel now must not leave it half recorded
	if err := merge(song.Path, res); err != nil {
		return err
	}
	if res.Alignment != nil { // the worker moved the lyrics by the nudge sent: what is left is any nudge made since
		var now library.Manifest
		cur, err := index.GetSong(ctx, r.DB, job.SongID)
		if err == nil {
			err = json.Unmarshal(cur.Manifest, &now)
		}
		if err == nil {
			_, err = library.SetLyricOffset(ctx, r.DB, job.SongID, int64(now.LyricOffsetMs)-req.LyricOffsetMs)
		}
		// After the clear, so a crash between the two loses the nudge rather than doubling it.
		if err == nil && req.LyricOffsetMs != 0 {
			err = shiftSource(song.Path, req.LyricOffsetMs)
		}
		if err != nil {
			return err
		}
	}
	_, err = library.IndexBundle(ctx, r.DB, song.Path)
	return err
}

// shiftSource moves every line of a bundle's source lyrics (library.LineLyrics) by ms, clamped at
// 0, as the worker moved them before it aligned: the nudge it baked into lyrics.json then stays in
// the timing on the next re-sync too.
func shiftSource(bundle string, ms int64) error {
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return err
	}
	raw, err := root.ReadFile(library.LineLyrics) // a root never follows a link out of the bundle
	_ = root.Close()
	if errors.Is(err, fs.ErrNotExist) { // none to move: the next run copies lyrics.json, nudged
		return nil
	}
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage // every field kept as written
	var lines []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if err := json.Unmarshal(doc["lines"], &lines); err != nil {
		return err
	}
	for _, line := range lines {
		for _, k := range []string{"startMs", "endMs"} {
			if at, err := strconv.ParseInt(string(line[k]), 10, 64); err == nil {
				line[k] = json.RawMessage(strconv.FormatInt(max(0, at+ms), 10))
			}
		}
	}
	// Maps of JSON that was just parsed always marshal.
	doc["lines"], _ = json.Marshal(lines)
	b, _ := json.Marshal(doc)
	return library.ReplaceFile(filepath.Join(bundle, library.LineLyrics), b)
}

// request is the job the worker reads on stdin (openapi.yaml#/components/schemas/AiJobRequest).
type request struct {
	ID            string `json:"id"`
	SongID        string `json:"songId"`
	BundlePath    string `json:"bundlePath"`
	LyricOffsetMs int64  `json:"lyricOffsetMs,omitempty"`
	AlignOnly     bool   `json:"alignOnly,omitempty"`
}

// result is the Job the worker prints when it ends (openapi.yaml#/components/schemas/Job).
type result struct {
	Status       string                     `json:"status"`
	Error        string                     `json:"error"`
	Assets       map[string]json.RawMessage `json:"assets"`
	Capabilities map[string]bool            `json:"capabilities"`
	Alignment    *library.Alignment         `json:"alignment"`
	Warnings     []string                   `json:"warnings"`
}

// work runs the worker on one bundle (workers/ai-separator/README.md, "Job request") and returns
// the done Job it printed.
func (r *Runner) work(ctx context.Context, job index.Job, request request) (result, error) {
	if len(r.Command) == 0 {
		return result{}, failure("No AI worker command is set on the server.")
	}
	req, err := json.Marshal(request)
	if err != nil {
		return result{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	var res result
	parsed, last, runErr := r.run(runCtx, job.ID, "-", bytes.NewReader(req), &res)
	msg := "The AI worker gave no result."
	if parsed && res.Error != "" {
		msg = "The AI worker failed: " + res.Error
	} else if runErr != nil && last != "" {
		msg = "The AI worker failed: " + last
	}
	var exit *exec.ExitError
	switch {
	// Done, though a stop or the deadline landed as it exited: it has changed the bundle already.
	case parsed && res.Status == index.JobDone && (runErr == nil || runCtx.Err() != nil):
		return res, nil
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return res, failure("The AI worker took longer than two hours.")
	case runCtx.Err() != nil:
		// shortcut: one stopped between saving lyrics.json and printing its Job (milliseconds)
		// leaves them unrecorded, with the nudge baked in and still set; have the worker write
		// to a file merge renames if that bites.
		return res, runCtx.Err() // cancelled, or the server is stopping
	case runErr != nil && !errors.As(runErr, &exit):
		return res, r.broken(ctx, "Could not start the AI worker.")
	case exit != nil && exit.ExitCode() == 2: // it rejected the request: it does not match this Encore
		return res, r.broken(ctx, msg)
	// A signal, and Encore sends one only through ctx; a launcher such as `uv run` reports its
	// child's as 128+N. The worker's own codes are below 4.
	case exit != nil && (exit.ExitCode() == -1 || exit.ExitCode() > 128):
		if job.Stops > 0 {
			return res, failure(stoppedMsg)
		}
		return res, waiting(stoppedMsg)
	}
	if r.check(ctx); r.Status().State != StateReady {
		return res, waiting(msg) // the worker broke, not the song: the check says why
	}
	return res, failure(msg)
}

// broken checks the worker again at once after it failed in a way no song causes, and returns msg
// as a reason to wait. It stays broken until a later check passes: one that passes now cannot see
// what broke the job, and the next queued job would break the same way.
func (r *Runner) broken(ctx context.Context, msg string) error {
	r.check(ctx)
	r.mu.Lock()
	if r.status.State == StateReady {
		r.status.State, r.status.Error = StateBroken, msg
	}
	r.mu.Unlock()
	return waiting(msg)
}

// run runs the worker with arg after its command and stdin until ctx is done, logging its stderr
// as job's, and decodes the last line of its stdout into v. It reports whether that line decoded,
// the last line of stderr and how the run ended.
func (r *Runner) run(ctx context.Context, job, arg string, stdin io.Reader, v any) (parsed bool, last string, err error) {
	cmd := exec.CommandContext(ctx, r.Command[0], slices.Concat(r.Command[1:], []string{arg})...) //nolint:gosec // the server owner's worker command
	cmd.Stdin = stdin
	out, logs := &capped{n: maxOutput}, &lineLog{job: job}
	cmd.Stdout, cmd.Stderr = out, logs
	stopTree(cmd)
	cmd.WaitDelay = 10 * time.Second // then a worker that ignores the stop is killed
	err = cmd.Run()
	logs.log(logs.buf)
	if err != nil {
		slog.Warn("ai worker", "job", job, "err", err)
	}
	b := bytes.TrimSpace(out.buf.Bytes())
	return json.Unmarshal(b[bytes.LastIndexByte(b, '\n')+1:], v) == nil, logs.last, err
}

// splitFailed starts the worker's warning that the lead and backing split failed (two stems);
// keptStems replaces it when merge keeps the three stems the song had.
const (
	splitFailed = "The lead and backing split failed"
	keptStems   = splitFailed + "; the song kept its earlier three stems."
)

// merge writes a done job's assets, capabilities, alignment and warnings into the bundle's
// manifest.json, keeping every other field as it was, including ones this package does not know.
// Two stems never replace three whose files are intact, and new lyrics clear reviewed.
func merge(bundle string, res result) error {
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for role, raw := range res.Assets {
		var a struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal(raw, &a) // no path fails below
		p := filepath.FromSlash(a.Path)
		info, err := root.Stat(p) // a root never follows a link out of the bundle
		if !filepath.IsLocal(p) || err != nil || !info.Mode().IsRegular() {
			slog.Warn("ai worker asset", "bundle", bundle, "role", role, "path", a.Path, "err", err)
			return failure("The AI worker returned a file that is not in the song's bundle.")
		}
	}
	return library.EditManifest(bundle, func(m map[string]json.RawMessage) error {
		assets, err := object(m["assets"])
		if err != nil {
			return err
		}
		caps, err := object(m["capabilities"])
		if err != nil {
			return err
		}
		jobAssets, jobCaps, warnings := res.Assets, []string{"hasThreeStems", "hasTwoStems", "hasWordSync"}, res.Warnings
		if slices.ContainsFunc(stems, func(s string) bool { return res.Assets[s] != nil }) {
			if res.Assets["backing"] == nil && intact(root, assets) { // the split failed this time
				jobAssets, jobCaps = maps.Clone(res.Assets), jobCaps[2:]
				for _, s := range stems {
					delete(jobAssets, s)
				}
				warnings = append(slices.DeleteFunc(slices.Clone(warnings), func(w string) bool { return strings.HasPrefix(w, splitFailed) }), keptStems)
			} else {
				for _, s := range stems { // the job's stems replace them all: two stems drop backing
					delete(assets, s)
				}
			}
		}
		if l := jobAssets["lyrics"]; l != nil && sha256Of(l) != sha256Of(assets["lyrics"]) {
			delete(m, "reviewed") // the user reviewed other lyrics
		}
		maps.Copy(assets, jobAssets)
		for _, c := range jobCaps {
			if v, ok := res.Capabilities[c]; ok {
				caps[c] = json.RawMessage(strconv.FormatBool(v))
			}
		}
		// Maps of JSON that was just parsed always marshal.
		m["assets"], _ = json.Marshal(assets)
		m["capabilities"], _ = json.Marshal(caps)
		if res.Alignment != nil {
			m["alignment"], _ = json.Marshal(res.Alignment)
		}
		delete(m, "warnings") // they say what the last upgrade could not do
		if len(warnings) > 0 {
			m["warnings"], _ = json.Marshal(warnings)
		}
		return nil
	})
}

// intact reports whether assets hold all three stems and each file still has its sha256, i.e. no
// job wrote over it.
func intact(root *os.Root, assets map[string]json.RawMessage) bool {
	for _, s := range stems {
		var a library.Asset
		if json.Unmarshal(assets[s], &a) != nil || !unchanged(root, a) {
			return false
		}
	}
	return true
}

// kept reports whether each stem in assets is still in the bundle with its sha256, so the worker
// reuses them rather than separating again (cli.py kept_stems).
func kept(bundle string, assets map[string]library.Asset) bool {
	root, err := os.OpenRoot(bundle)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	for _, s := range stems {
		if a, ok := assets[s]; ok && !unchanged(root, a) {
			return false
		}
	}
	return true
}

// unchanged reports whether asset a's file is in root with its sha256.
func unchanged(root *os.Root, a library.Asset) bool {
	f, err := root.Open(filepath.FromSlash(a.Path))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == a.SHA256
}

// sha256Of returns a manifest asset's sha256, "" for none.
func sha256Of(asset json.RawMessage) string {
	var a library.Asset
	_ = json.Unmarshal(asset, &a) // none: ""
	return a.SHA256
}

// object decodes a JSON object into its fields; missing or null is empty.
func object(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var o map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, err
		}
	}
	if o == nil {
		o = map[string]json.RawMessage{}
	}
	return o, nil
}

// capped keeps the first n bytes written to it and drops the rest, so a runaway worker cannot
// fill memory. Not an embedded Buffer: io.Copy would use its ReadFrom and skip the cap.
type capped struct {
	buf bytes.Buffer
	n   int
}

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), max(c.n-c.buf.Len(), 0))])
	return len(p), nil
}

// lineLog logs each line the worker writes to stderr and keeps the last one; of a progress bar
// redrawn with \r it logs what a terminal would end up showing.
type lineLog struct {
	job, last string
	buf       []byte
}

func (l *lineLog) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		line, rest, ok := bytes.Cut(l.buf, []byte("\n"))
		if !ok {
			break
		}
		l.log(line)
		l.buf = rest
	}
	if len(l.buf) > maxLogLine {
		l.buf = l.buf[len(l.buf)-maxLogLine:]
	}
	return len(p), nil
}

func (l *lineLog) log(line []byte) {
	line = bytes.TrimRight(line, "\r")
	if line = bytes.TrimSpace(line[bytes.LastIndexByte(line, '\r')+1:]); len(line) > 0 {
		l.last = string(line)
		slog.Info("ai worker", "job", l.job, "line", l.last)
	}
}
