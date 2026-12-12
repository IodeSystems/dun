//go:build unix

package acpgw

import (
	"os"
	"syscall"
)

// fileOwner is fi's owner and inode; ok is false where the system does not
// say.
func fileOwner(fi os.FileInfo) (uid int, ino uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), uint64(st.Ino), true
}
