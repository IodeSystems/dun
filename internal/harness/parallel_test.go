package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// The harness tests ran one at a time: t.Setenv (DUN_HOME, HOME, TMPDIR in
// most helpers) forbids t.Parallel, and the package was the slowest of
// make test, about 155 s of mostly waiting (i_1m7rcydjs33e96z8aghtwq,
// 2026-12-07). A test that calls parallel(t) runs beside the others.
//
// A parallel test shares the process's DUN_HOME, HOME and TMPDIR, which
// TestMain points at a temp dir of this run: the helpers below give a
// serial test its own and leave a parallel one on the shared ones. So a
// parallel test may not:
//   - t.Setenv, or set a package var another test reads (Config.Getenv and
//     Config.Waits are the per-harness ways);
//   - write what every harness reads from DUN_HOME itself: the user server
//     list (AddServer, a global SetServerOn), config.json, effort.json,
//     rules, capabilities (a project's state and a session's files are its
//     own: each test has its own workspace and, with testSessionFile, its
//     own session id);
//   - count or list what is in DUN_HOME.
//
// Go runs every serial top-level test first and the parallel ones after,
// together, so a serial test's t.Setenv never overlaps a parallel test.

// parallelTests are the top-level tests that called parallel.
var parallelTests sync.Map

// parallel marks t parallel: t.Parallel, and the helpers stop giving it a
// private DUN_HOME, HOME or TMPDIR.
func parallel(t *testing.T) {
	t.Helper()
	parallelTests.Store(t.Name(), true)
	t.Parallel()
}

// isParallel says whether t, or the top-level test it is under, called
// parallel: t.Setenv panics in either.
func isParallel(t testing.TB) bool {
	top, _, _ := strings.Cut(t.Name(), "/")
	_, ok := parallelTests.Load(top)
	return ok
}

// testHome gives a serial test a DUN_HOME of its own; a parallel one keeps
// the shared one. It returns the home in force.
func testHome(t testing.TB) string {
	t.Helper()
	if isParallel(t) {
		return os.Getenv("DUN_HOME")
	}
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	return home
}

// testUserHome is testHome for HOME.
func testUserHome(t testing.TB) {
	t.Helper()
	if !isParallel(t) {
		t.Setenv("HOME", t.TempDir())
	}
}

// testTmp is testHome for TMPDIR.
func testTmp(t testing.TB) {
	t.Helper()
	if !isParallel(t) {
		t.Setenv("TMPDIR", t.TempDir())
	}
}

// withEnv is a Config option: the harness reads env for its DUN_* knobs
// (Config.Getenv), the process's environment for the rest.
func withEnv(env map[string]string) func(*Config) {
	return func(c *Config) {
		c.Getenv = func(k string) string {
			if v, ok := env[k]; ok {
				return v
			}
			return os.Getenv(k)
		}
	}
}

var sessionSeq atomic.Int64

// testSessionFile is a session file in dir. The session's id is the file's
// name, and the isolation tmp, the jobs dir and the control socket are
// named by it under the shared TMPDIR: a parallel test's must not be
// another's ("s" was every test's). Short, for the socket's 104-byte path.
func testSessionFile(t testing.TB, dir string) string {
	if !isParallel(t) {
		return filepath.Join(dir, "s.jsonl")
	}
	return filepath.Join(dir, fmt.Sprintf("s%d-%d.jsonl", os.Getpid(), sessionSeq.Add(1)))
}

// keepGoCaches pins the go command's build and module caches (and its env
// file) to the ones it uses now, before TestMain moves HOME: under an empty
// HOME, builtDun's `go build` recompiled every dependency (cmd/dun's
// TestMain does the same, docs/notes/test-times.md).
func keepGoCaches() {
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOENV").Output()
	if err != nil {
		return // no go command: builtDun fails on its own, as before
	}
	v := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, k := range []string{"GOCACHE", "GOMODCACHE", "GOENV"} {
		if i < len(v) && v[i] != "" && os.Getenv(k) == "" {
			os.Setenv(k, v[i])
		}
	}
}
