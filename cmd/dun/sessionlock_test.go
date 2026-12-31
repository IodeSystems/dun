package main

import (
	"bufio"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// A standalone `dun --continue -p` refuses a session an engine runs on
// (dund's engines are `dun --engine`): two writers on one transcript
// interleave their turns. Once that engine has exited, the same command
// runs.
func TestHeadlessContinueRefusesALiveSession(t *testing.T) {
	if testing.Short() {
		t.Skip("runs an engine and dun -p on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	// home is short: the engine's control sockets go under it (DUN_HOME,
	// XDG_RUNTIME_DIR), and t.TempDir under a long GOTMPDIR passes
	// MaxSockPath; the engine then exits before its first turn ends.
	home, ws := shortDir(t), t.TempDir()
	env := append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
		"XDG_RUNTIME_DIR="+home, "RAGLIT_ROOT="+home+"/rag",
		"DUN_URL="+llm.srv.URL+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=")

	eng := exec.Command(testDun(t), "--engine", "--no-suggest", "--workspace", ws)
	eng.Dir, eng.Env = ws, env
	var engErr syncBuf
	eng.Stderr = &engErr
	stdin, err := eng.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := eng.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		_ = eng.Process.Kill() // this test's own engine, by its handle
		_ = eng.Wait()
	})
	events := make(chan proto.Event, 256)
	go func() {
		defer close(events)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(what string, match func(proto.Event) bool) proto.Event {
		t.Helper()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatalf("the engine ended before %s; stderr:\n%s", what, engErr.String())
				}
				if match(ev) {
					return ev
				}
			case <-testwait.After(t):
				t.Fatalf("no %s", what)
			}
		}
	}
	id := next("the session event", func(ev proto.Event) bool { _, ok := ev.Payload.(*proto.Session); return ok }).Payload.(*proto.Session).ID
	b, _ := json.Marshal(proto.NewCommand("", &proto.User{Content: "plain: first"}))
	if _, err := stdin.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
	next("the turn's end", func(ev proto.Event) bool { _, ok := ev.Payload.(*proto.Done); return ok })

	cont := func() (string, string, int) {
		c := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--continue", "-p", "plain: second")
		c.Dir, c.Env = ws, env
		var out, errb strings.Builder
		c.Stdout, c.Stderr = &out, &errb
		_ = c.Run()
		return out.String(), errb.String(), c.ProcessState.ExitCode()
	}
	out, errOut, code := cont()
	if code != 1 || out != "" || !strings.Contains(errOut, "session "+id+" is open in another engine") {
		t.Fatalf("--continue -p on the live session %s: exit %d\nstdout: %s\nstderr: %s", id, code, out, errOut)
	}

	stdin.Close() // the engine drains and exits
	next("the engine's exit", func(ev proto.Event) bool { _, ok := ev.Payload.(*proto.Exit); return ok })
	_ = eng.Wait()
	if out, errOut, code := cont(); code != 0 || !strings.Contains(out, "The answer is 42.") || !strings.Contains(errOut, "resumed session "+id) {
		t.Fatalf("--continue -p after the engine exited: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
}
