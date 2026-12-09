//go:build !unix

package ai

import "os/exec"

// stopTree leaves a stop of cmd as exec does it: a kill of cmd alone.
// shortcut: a launcher's children (uv run's worker, its ffmpeg) outlive a stop here; run the worker
// in a job object once the server runs on Windows.
func stopTree(*exec.Cmd) {}
