package testfixture

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// ShmDir is a directory for a test on /dev/shm, a tmpfs where an fsync
// writes nothing, when the box has one that runs programs; else
// t.TempDir(). Removed at the test's end. For a test whose subject is not
// durability but whose code fsyncs a lot, or writes large files: on a
// busy disk each fsync waits for writeback (docs/notes/test-times.md
// "The runner's disk", "dund's rag tests and fsync", "acpgw in
// parallel").
func ShmDir(t testing.TB) string {
	t.Helper()
	if !shmRuns() {
		return t.TempDir()
	}
	d, err := os.MkdirTemp("/dev/shm", "dun-test-")
	if err != nil {
		return t.TempDir()
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// shmRuns says whether /dev/shm takes files and runs them (not mounted
// noexec): the tests put binaries there and run them. Once a process.
var shmRuns = sync.OnceValue(func() bool {
	d, err := os.MkdirTemp("/dev/shm", "dun-test-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(d)
	p := filepath.Join(d, "ok")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		return false
	}
	return exec.Command(p).Run() == nil
})
