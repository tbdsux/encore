//go:build unix

package ai

import (
	"os/exec"
	"syscall"
)

// stopTree makes a stop of cmd stop its whole process tree: cmd runs in its own process group,
// and a stop sends SIGTERM to the group. Killing cmd alone would leave its children running: uv
// run starts the worker as one and cannot pass a SIGKILL on, and the worker starts ffmpeg.
func stopTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}
