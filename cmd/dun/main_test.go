package main

import (
	"flag"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctlmain"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/update/updatetest"
)

// TestMain keeps every test off the real $DUN_HOME: a test that makes a
// worktree registers its temp repo as a project, and that must land in a temp
// home, not in ~/.dun/projects.json.
func TestMain(m *testing.M) {
	// Run by the name dunctl (binDir's link to this binary, on bash's
	// PATH): this test binary is dunctl, as dun is (internal/ctlmain), so
	// the CLI-through-bash tests need no dun built for them.
	if ctlmain.IsCmdName(os.Args[0]) {
		os.Exit(ctlmain.Main(os.Args[1:]))
	}
	if os.Getenv(asDunEnv) == "1" {
		asDun() // this tree's dun (testDun), not a test run
		return
	}
	if os.Getenv(fakeMCPEnv) != "" {
		fakeStdioMCP() // a fake MCP server (mcpcli_test.go), not a test run
		return
	}
	if os.Getenv(asNextProtoEnv) != "" {
		asNextProto() // this tree's dun a protocol version on (acp_crossbuild_test.go), not a test run
		return
	}
	updatetest.UseFakeBuilds() // toolver_test.go's go-installed tool stand-ins
	home, err := os.MkdirTemp("", "dun-cmd-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("DUN_HOME", home)
	// And off the real home directory: a harness reads the user's rules
	// files (~/AGENTS.md, ~/CLAUDE.md, ~/.claude/CLAUDE.md, dun/rules.go).
	os.Setenv("HOME", home)
	// Off the user's shared tool daemons: a real raglit would read ~/.raglit.
	os.Setenv("XDG_RUNTIME_DIR", home)
	os.Setenv("RAGLIT_ROOT", home+"/rag")
	os.Setenv("DUN_REGISTRY", "off") // never the network
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// asDunEnv=1 makes this test binary dun: TestMain runs main() instead of
// the tests. The test binary is this tree's dun, every line of it, so the
// tests that run dun run it, and no test needs a dun built for it
// (docs/decisions.md "Tests need no prebuilt fixtures: the test binary is
// the binary"). What dun starts of itself (dund's engines, a re-exec: its
// os.Executable) inherits the variable and is dun too.
const asDunEnv = "DUN_TEST_MAIN"

// quietJobEndEnv, a duration, is harness.QuietJobEnd in the duns a test
// runs (asDun): a job-quiet case waits 1s, not 30s.
const quietJobEndEnv = "DUN_TEST_QUIET_JOB_END"

// clockGateEnv, a FIFO's path, makes the turn clock's timers in the duns
// a test runs (asDun) fire when the test opens the FIFO to write, not
// after their duration: a --timeout case cuts at a point the test chose
// (after the model's first token is printed), whatever the box's load.
const clockGateEnv = "DUN_TEST_CLOCK_GATE"

// echoGateEnv, a FIFO's path, holds each turn of the duns a test runs
// after its CompleteAsk (afterCompleteAsk), between the message's echo
// and its write: the dun writes <fifo>.at, then waits for the test to open
// the FIFO to write.
const echoGateEnv = "DUN_TEST_ECHO_GATE"

// openClockGate fires the timers armed on the gate fifo: its open meets
// their opens. Blocks until one is armed.
func openClockGate(t *testing.T, fifo string) {
	t.Helper()
	f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// newClockGate is a FIFO for clockGateEnv.
func newClockGate(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "clock")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// asDun is main() in this test binary. go test's -test.* flags are on
// flag.CommandLine (testing.Init) and dun's own go there too: a fresh set
// keeps them out of dun's parsing and its --help. Its Usage calls
// flag.Usage, as the flag package's own CommandLine does (main sets it).
func asDun() {
	if d, err := time.ParseDuration(os.Getenv(quietJobEndEnv)); err == nil {
		harness.QuietJobEnd = d // a test's short quiet end, in each dun it runs (dund's engines too)
	}
	if gate := os.Getenv(clockGateEnv); gate != "" {
		clockAfter = func(_ time.Duration, f func()) func() bool {
			var stopped atomic.Bool
			go func() {
				// The open returns when the test opens it to write: the
				// gate, not the duration. A stopped timer's open is left
				// to the process's exit.
				if g, err := os.Open(gate); err == nil {
					g.Close()
					if !stopped.Load() {
						f()
					}
				}
			}()
			return func() bool { return !stopped.Swap(true) }
		}
	}
	if gate := os.Getenv(echoGateEnv); gate != "" {
		afterCompleteAsk = func() {
			_ = os.WriteFile(gate+".at", nil, 0o600)
			if g, err := os.Open(gate); err == nil {
				g.Close()
			}
		}
	}
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	flag.CommandLine.Usage = func() { flag.Usage() }
	main()
}

// testDun is this tree's dun as a path a test runs as it runs any dun:
// this test binary as dun (asDun), behind a script named dun that sets
// asDunEnv (so it holds whatever environment the test gives the command).
// One per process.
func testDun(t testing.TB) string {
	t.Helper()
	testDunOnce.Do(func() {
		testDunPath, testDunErr = dunScript(os.Getenv("DUN_HOME"), asDunEnv)
	})
	if testDunErr != nil {
		t.Fatal(testDunErr)
	}
	return testDunPath
}

var (
	testDunOnce sync.Once
	testDunPath string
	testDunErr  error
)

// dunScript writes dir/<env>/dun, a script that runs this test binary with
// env=1, and returns its path.
func dunScript(dir, env string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, "bin-"+env, "dun")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, []byte("#!/bin/sh\n"+env+"=1 exec '"+self+"' \"$@\"\n"), 0o755)
}
