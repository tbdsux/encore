//go:build !darwin && !linux

package sources

import (
	"io/fs"
	"time"
)

// accessed is zero: Sweep goes by the time a file was written alone here.
func accessed(fs.FileInfo) time.Time { return time.Time{} }
