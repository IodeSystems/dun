package dund

import (
	"os"
	"testing"
)

// TestMain keeps every test off the real $DUN_HOME: a session's snapshot
// writes under its sessions/ (it was ~/.dun/sessions/-tmp-Test…, 1,200 of
// them by 2026-11-04).
func TestMain(m *testing.M) {
	if os.Getenv(fakeMCPEnv) != "" {
		fakeStdioMCP() // a fake MCP server (mcpsock_test.go), not a test run
		return
	}
	if os.Getenv(fakeEnvEngineEnv) != "" {
		fakeEnvEngine() // an engine that says its environment (clientrun_test.go)
		return
	}
	// No /proc by default: a test run from inside a dun session (an
	// agent's shell) would otherwise read as that session's client
	// (insession.go, clientrun.go). The tests that need one make it.
	procRoot = os.TempDir() + "/dund-test-no-proc"
	home, err := os.MkdirTemp("", "dund-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("DUN_HOME", home)
	// The sessions' sockets too (ctl.SockDir), off the user's
	// $XDG_RUNTIME_DIR/dun.
	os.Setenv("XDG_RUNTIME_DIR", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
