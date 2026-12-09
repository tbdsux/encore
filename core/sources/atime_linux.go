package sources

import (
	"io/fs"
	"syscall"
	"time"
)

// accessed is when a file was last read, or zero where the system does not say.
func accessed(info fs.FileInfo) time.Time {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Atim.Unix())
	}
	return time.Time{}
}
