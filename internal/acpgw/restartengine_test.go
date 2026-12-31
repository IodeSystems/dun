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

// fakeDunTreeEnv is the JSON the fake's `dun session <id> stop-tree
// --json` prints (proto.StopAllResult); unset, {}: nothing under it.
const fakeDunTreeEnv = "ACPGW_FAKE_DUN_TREE"

// fakeDunSession is `dun session <id> restart|stop|stop-tree` for the
// fake agent: its arguments appended to $ACPGW_FAKE_DUN_ARGS, refused
// with $ACPGW_FAKE_DUN_REFUSE's text; stop-tree prints $ACPGW_FAKE_DUN_TREE.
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
	if len(os.Args) > 3 && os.Args[3] == "stop-tree" {
		if v := os.Getenv(fakeDunTreeEnv); v != "" {
			fmt.Println(v)
		} else {
			fmt.Println("{}")
		}
		return
	}
	fmt.Println("restarted")
}

func restartServer(t *testing.T, refuse string) (*desk, string, *httptest.Server) {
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
	return d, argsFile, hs
}

// The desk's Restart engine runs the host's `dun session <id> restart` and
// answers once it is done; the mutations restartEngine and stopEngine run
// the same (apiops.go).
func TestRestartEngineRunsDun(t *testing.T) {
	t.Parallel()
	d, argsFile, hs := restartServer(t, "")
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
	ref := map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid}}
	if v := mustFields(t, hs, `mutation($b: dun_SessionRefInput!) { dun { v1 { restartEngine(body: $b) { restarted } } } }`, ref)["restartEngine"]; string(v) != `{"restarted":true}` {
		t.Fatalf("the mutation restartEngine: %s", v)
	}
	if v := mustFields(t, hs, `mutation($b: dun_SessionRefInput!) { dun { v1 { stopEngine(body: $b) { stopped } } } }`, ref)["stopEngine"]; string(v) != `{"stopped":true}` {
		t.Fatalf("the mutation stopEngine: %s", v)
	}
	b, _ = os.ReadFile(argsFile)
	if got := strings.TrimSpace(string(b)); got != "session "+sid+" restart\nsession "+sid+" restart\nsession "+sid+" stop" {
		t.Fatalf("ran dun %q", got)
	}
}

// dun's refusal is the answer's error, in its words.
func TestRestartEngineSaysWhyNot(t *testing.T) {
	t.Parallel()
	d, _, hs := restartServer(t, "dun session restart: dund is not running, so no engine runs session x")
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
	// The mutation: the same words; no sessionId and no such agent refused.
	doc := `mutation($b: dun_SessionRefInput!) { dun { v1 { restartEngine(body: $b) { restarted } } } }`
	if _, msg, code := op(t, hs, doc, map[string]any{"b": map[string]any{"agent": "fake", "sessionId": sid}}, "restartEngine"); code != 502 || !strings.Contains(msg, "dund is not running") {
		t.Fatalf("the mutation restartEngine: %d %s", code, msg)
	}
	if _, msg, code := op(t, hs, doc, map[string]any{"b": map[string]any{"agent": "fake", "sessionId": ""}}, "restartEngine"); code != 400 || msg != "sessionId is required" {
		t.Fatalf("the mutation with no sessionId: %d %s", code, msg)
	}
	if _, msg, code := op(t, hs, doc, map[string]any{"b": map[string]any{"agent": "nope", "sessionId": sid}}, "restartEngine"); code != 404 || msg != "no agent nope" {
		t.Fatalf("the mutation on no such agent: %d %s", code, msg)
	}
}
