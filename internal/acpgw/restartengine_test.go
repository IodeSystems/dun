package acpgw

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDunRefuseEnv makes the fake's `dun session <id> restart` fail.
const fakeDunRefuseEnv = "ACPGW_FAKE_DUN_REFUSE"

// fakeDunSession is `dun session <id> restart` for the fake agent: its
// arguments appended to $ACPGW_FAKE_DUN_ARGS, refused with
// $ACPGW_FAKE_DUN_REFUSE's text.
func fakeDunSession() {
	if f := os.Getenv(fakeDunArgsEnv); f != "" {
		if fh, err := os.OpenFile(f, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(fh, strings.Join(os.Args[1:], " "))
			fh.Close()
		}
	}
	if why := os.Getenv(fakeDunRefuseEnv); why != "" {
		fmt.Fprintln(os.Stderr, why)
		os.Exit(1)
	}
	fmt.Println("restarted")
}

func restartServer(t *testing.T, refuse string) (*desk, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	yes := true
	env := map[string]string{fakeAgentEnv: "1", fakeLoadEnv: "1", fakeDunArgsEnv: argsFile}
	if refuse != "" {
		env[fakeDunRefuseEnv] = refuse
	}
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes, Env: env}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	return d, argsFile
}

// The desk's Restart engine runs the host's `dun session <id> restart` and
// answers once it is done.
func TestRestartEngineRunsDun(t *testing.T) {
	d, argsFile := restartServer(t, "")
	sid := d.newSessionIn(t.TempDir())
	id := d.request(methodRestartEngine, map[string]any{"sessionId": sid})
	g, _ := d.until("the restart's answer", isResponse(id))
	if g.Error != nil || !strings.Contains(string(g.Result), `"restarted":true`) {
		t.Fatalf("answer %s %s", g.Result, g.Error)
	}
	b, _ := os.ReadFile(argsFile)
	if got := strings.TrimSpace(string(b)); got != "session "+sid+" restart" {
		t.Fatalf("ran dun %q", got)
	}
}

// dun's refusal is the answer's error, in its words.
func TestRestartEngineSaysWhyNot(t *testing.T) {
	d, _ := restartServer(t, "dun session restart: dund is not running, so no engine runs session x")
	sid := d.newSessionIn(t.TempDir())
	id := d.request(methodRestartEngine, map[string]any{"sessionId": sid})
	g, _ := d.until("the restart's answer", isResponse(id))
	if g.Error == nil || !strings.Contains(string(g.Error), "dund is not running") {
		t.Fatalf("answer %s %s", g.Result, g.Error)
	}
	id = d.request(methodRestartEngine, map[string]any{})
	if g, _ := d.until("no session's answer", isResponse(id)); g.Error == nil {
		t.Fatalf("no sessionId: %s", g.Result)
	}
}
