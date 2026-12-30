package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// `dun -p` through dund (DUN_P_DUND=1) keeps the scripting contract: the
// golden cases' stdout and exit code are a standalone run's
// (testdata/headless). stderr says the session is dund's; its lines about
// the engine's start (the servers it spawns) are the engine's, in dund's
// log.
func TestHeadlessThroughDund(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model, one of each a case")
	}
	t.Parallel()
	cases := []struct {
		name   string
		args   []string
		stdin  string
		signal bool // SIGINT once the first token is printed
	}{
		{name: "plain", args: []string{"-p", "plain: say the answer"}},
		{name: "stdin-task", args: []string{"-p"}, stdin: "plain: from stdin\n"},
		{name: "ask", args: []string{"-p", "ask: pick a color"}, stdin: "2\n"},
		{name: "fatal", args: []string{"-p", "fail: the endpoint refuses"}},
		{name: "interrupted", args: []string{"-p", "hang: until interrupted"}, signal: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			llm := newGoldenLLM(t)
			home, ws := shortDir(t), t.TempDir()
			t.Cleanup(func() { stopDundOf(t, home) }) // the dund this run started, by its pidfile
			cmd := exec.Command(testDun(t), append([]string{"--workspace", ws, "--no-suggest"}, c.args...)...)
			cmd.Dir = ws
			cmd.Env = append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1")
			cmd.Stdin = strings.NewReader(c.stdin)
			var out, errb syncBuf
			cmd.Stdout, cmd.Stderr = &out, &errb
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if c.signal {
				testwait.Recv(t, "the model asked", 0, llm.hung)
				testwait.Until(t, "the first token printed", 0, func() bool { return strings.Contains(errb.String(), "Starting") })
				_ = cmd.Process.Signal(syscall.SIGINT) // this test's own process, by its handle
			}
			_ = cmd.Wait()
			want, err := os.ReadFile(filepath.Join("testdata", "headless", c.name+".golden"))
			if err != nil {
				t.Fatal(err)
			}
			head, _, _ := strings.Cut(string(want), "--- stderr ---\n")
			got := "exit: " + strconv.Itoa(cmd.ProcessState.ExitCode()) + "\n--- stdout ---\n" + out.String()
			stderr := errb.String()
			if got != head || !strings.Contains(stderr, "(through dund)") {
				t.Fatalf("through dund:\n%s--- stderr ---\n%s\nwant:\n%s", got, stderr, head)
			}
		})
	}
}

// A flag the feed does not carry yet keeps the run standalone, and says
// so; the run is a standalone run's.
func TestHeadlessThroughDundCut(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	t.Cleanup(func() { stopDundOf(t, home) })
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--tool-call-turn-limit", "9", "-p", "plain: say the answer")
	cmd.Dir = ws
	cmd.Env = append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1")
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	if cmd.ProcessState.ExitCode() != 0 || out.String() != "The answer is 42.\n" ||
		!strings.Contains(errb.String(), "not with --tool-call-turn-limit yet; this run is standalone") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), errb.String())
	}
}

func TestHeadlessDundCut(t *testing.T) {
	if cut := headlessDundCut([]string{"p", "workspace", "model", "timeout"}); cut != "" {
		t.Fatalf("carried flags cut: %q", cut)
	}
	if cut := headlessDundCut([]string{"p", "worktree", "media"}); cut != "--worktree, --media" {
		t.Fatalf("cut = %q", cut)
	}
}

// headlessEnv is a `dun -p` run's environment on home and the fake model
// at url (TestHeadlessGolden's).
func headlessEnv(home, url string) []string {
	return append(noGitEnv(), "DUN_HOME="+home, "HOME="+home, "DUN_REGISTRY=off", "DUN_NO_AUTOBUILD=1",
		"DUN_NO_SELFUPDATE=1", "DUN_MEMORY=0", "DUN_CODE_SEARCH=0", "DUN_USER_RULES=0", "DUN_NO_BROWSER=1",
		"XDG_RUNTIME_DIR="+home, "RAGLIT_ROOT="+home+"/rag",
		"DUN_URL="+url+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=")
}

// shortDir is a temporary directory with a short path: dund's socket in
// it stays under sun_path's ~104 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "hd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}
