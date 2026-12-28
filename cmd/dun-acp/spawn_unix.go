//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// spawnDetached starts name in its own session with no stdio, and leaves
// it: it outlives this process (dun-acp update restarts the gateway that
// started it).
func spawnDetached(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	c.Env = os.Environ()
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// pidAlive: a process pid runs (a signal 0 reaches it, or it is another
// user's).
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// fileID names path's file (device and inode), "" when it is not there:
// a rename keeps it, a new file has another.
func fileID(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
}

// writable: this user may create files in dir.
func writable(dir string) bool { return syscall.Access(dir, 2) == nil }
