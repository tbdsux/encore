package ai

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// FindWorker returns the AI worker's program and leading arguments, or nil when there is none:
// ENCORE_AI_WORKER, else the worker `bun run worker:install` put in dataDir or in its default
// folder (the desktop app's data folder, so encore-server finds it too), else ai-separator on PATH.
func FindWorker(getenv func(string) string, dataDir string) []string {
	// shortcut: split on spaces with no quoting, so a path with spaces needs a wrapper script;
	// parse shell quoting once someone needs it.
	command := strings.Fields(getenv("ENCORE_AI_WORKER"))
	if n := len(command); n > 0 && command[n-1] == "-" { // it used to end with the request argument
		command = command[:n-1]
	}
	if len(command) > 0 {
		return command
	}
	dirs := []string{dataDir}
	if config, err := os.UserConfigDir(); err == nil { // scripts/worker-install.sh's default
		dirs = append(dirs, filepath.Join(config, "Encore"))
	}
	for _, dir := range dirs {
		// LookPath tries a path with a separator as it is: there when it is an executable file.
		if bin, err := exec.LookPath(filepath.Join(dir, "ai-worker", "bin", "ai-separator")); err == nil {
			return []string{bin}
		}
	}
	if bin, err := exec.LookPath("ai-separator"); err == nil {
		return []string{bin}
	}
	return nil
}
