//go:build unix

package trust

import (
	"os"
	"syscall"
)

// ownerOf is the uid owning p (not following a link).
func ownerOf(p string) (int, bool) {
	st, err := os.Lstat(p)
	if err != nil {
		return 0, false
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(s.Uid), true
}
