//go:build unix

package main

import (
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
