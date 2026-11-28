package ctl

import (
	"os"
	"syscall"
)

// OwnedByMe reports whether fi is owned by this process's uid.
func OwnedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
