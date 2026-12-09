//go:build unix

package ai

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/encore-karaoke/encore/core/index"
)

func TestStopEndsTheWorkersChildren(t *testing.T) {
	db, bundle := testBundle(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	// As uv run does, the command starts the worker as its child.
	r := NewRunner(db, fakeWorker(t, bundle, "sleep 60 & echo $! > '"+pidFile+"'; wait"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		_, _ = r.work(ctx, index.Job{ID: "ai-1", SongID: songID}, request{ID: "ai-1", SongID: songID, BundlePath: bundle})
		close(done)
	}()
	pid := childPID(t, pidFile)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second): // the child holding the pipes would hang it for WaitDelay
		t.Fatal("the stop waited for the worker's child")
	}
	waitGone(t, pid)
}

func TestCancelStopsTheRunningJob(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	r := NewRunner(db, fakeWorker(t, bundle, "sleep 60 & echo $! > '"+pidFile+"'; wait"))
	job, err := r.Enqueue(ctx, songID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { done <- r.next(ctx) }()
	pid := childPID(t, pidFile)
	if r.Cancel("ai-other") {
		t.Error("Cancel stopped a job it is not running")
	}
	if _, err := index.CancelJob(ctx, db, job.ID); err != nil { // as the API does, before Cancel
		t.Fatal(err)
	}
	if !r.Cancel(job.ID) {
		t.Fatal("Cancel did not find the running job")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the job kept running")
	}
	waitGone(t, pid)
	if got, _, err := index.LatestJob(ctx, db, index.JobUpgrade, songID, ""); err != nil || got.Status != index.JobCancelled || got.Error != "" {
		t.Errorf("job = %+v, %v; want it cancelled", got, err)
	}
	if raw, err := os.ReadFile(filepath.Join(bundle, "manifest.json")); err != nil || string(raw) != manifest {
		t.Errorf("a cancelled job changed the manifest: %s, %v", raw, err)
	}
	if r.Cancel(job.ID) {
		t.Error("Cancel found a job that ended")
	}
}

// A cancel landing after the worker printed its done Job, as it exits, still records the job:
// the worker has moved the lyrics by the nudge already, so the nudge must go.
func TestCancelAfterTheWorkerIsDone(t *testing.T) {
	ctx := t.Context()
	db, bundle := testBundle(t)
	printed := filepath.Join(t.TempDir(), "printed")
	three := stem("instrumental", "stems/instrumental.opus") + "," + stem("backing", "stems/backing.opus") + "," + stem("lead", "stems/lead.opus")
	r := NewRunner(db, fakeWorker(t, bundle, writeStems+"\n"+
		doneJob(three, `,"capabilities":{"hasThreeStems":true},"alignment":{"lines":2,"aligned":2,"shiftMs":-1500}`)+
		"\ntouch '"+printed+"'; sleep 60"))
	writeSource(t, bundle)
	offset := int64(-1500)
	job, err := r.EnqueueResync(ctx, songID, &offset)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { done <- r.next(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(printed); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker never printed its Job")
		}
	}
	if _, err := index.CancelJob(ctx, db, job.ID); err != nil {
		t.Fatal(err)
	}
	r.Cancel(job.ID)
	<-done
	m := manifestOf(t, bundle)
	if m.Alignment == nil || m.Alignment.ShiftMs != -1500 || m.LyricOffsetMs != 0 || readSource(t, bundle) != nudgedSource {
		t.Errorf("after a cancel as the worker exited: alignment %+v, nudge %d, source %s; want the job recorded and the nudge moved into the source",
			m.Alignment, m.LyricOffsetMs, readSource(t, bundle))
	}
}

// Quitting during a job puts it back in the queue as it was: a quit is not a crash.
func TestQuitPutsTheJobBack(t *testing.T) {
	db, bundle := testBundle(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	r := NewRunner(db, fakeWorker(t, bundle, "sleep 60 & echo $! > '"+pidFile+"'; wait"))
	ctx, quit := context.WithCancel(t.Context())
	job, err := r.Enqueue(ctx, songID, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan bool)
	go func() { done <- r.next(ctx) }()
	pid := childPID(t, pidFile)
	quit()
	<-done
	waitGone(t, pid)
	if err := index.RequeueRunning(t.Context(), db); err != nil { // the next start
		t.Fatal(err)
	}
	if got, _, err := index.LatestJob(t.Context(), db, index.JobUpgrade, songID, ""); err != nil || got.ID != job.ID ||
		got.Status != index.JobQueued || got.Attempts != 0 || got.Stops != 0 {
		t.Errorf("job after a quit = %+v, %v; want it queued as before", got, err)
	}
}

// childPID waits for the fake worker to write its child's pid into pidFile and returns it.
func childPID(t *testing.T, pidFile string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(pidFile)
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			return n
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker never started its child")
		}
	}
}

// waitGone fails the test unless the process ends within 2 s, and kills it then.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the worker's child outlived the stop")
		}
	}
}
