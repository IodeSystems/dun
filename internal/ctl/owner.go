package ctl

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// OwnedByMe reports whether fi is owned by this process's uid.
func OwnedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// CheckSocket is the check a client makes before it sends a token to a
// socket it found by path (not one its environment named): the socket is
// this uid's, and its directory is this uid's or root's and not writable
// by every user unless sticky (/tmp; a group-writable dir is taken: a
// user's private group). Another local user could bind a path in
// a shared dir first and read the token.
func CheckSocket(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s: not a socket", path)
	}
	if !OwnedByMe(fi) {
		return fmt.Errorf("%s: owned by another user", path)
	}
	dir := filepath.Dir(path)
	di, err := os.Stat(dir)
	if err != nil {
		return err
	}
	st, ok := di.Sys().(*syscall.Stat_t)
	if !ok || (int(st.Uid) != os.Getuid() && st.Uid != 0) {
		return fmt.Errorf("%s: its directory is another user's", path)
	}
	if di.Mode().Perm()&0o002 != 0 && di.Mode()&os.ModeSticky == 0 {
		return fmt.Errorf("%s: its directory is writable by others", path)
	}
	return nil
}
