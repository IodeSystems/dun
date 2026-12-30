package main

import (
	"bytes"
	"image"
	"image/png"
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
		gate   bool // the --timeout fires once the first token is printed (clockGateEnv)
		env    []string
		git    bool
	}{
		{name: "plain", args: []string{"-p", "plain: say the answer"}},
		{name: "stdin-task", args: []string{"-p"}, stdin: "plain: from stdin\n"},
		{name: "ask", args: []string{"-p", "ask: pick a color"}, stdin: "2\n"},
		{name: "fatal", args: []string{"-p", "fail: the endpoint refuses"}},
		{name: "interrupted", args: []string{"-p", "hang: until interrupted"}, signal: true},
		{name: "tool-diff", args: []string{"--worktree", "-p", "edit: write hello.txt"}, git: true},
		{name: "timeout", args: []string{"--timeout", "2s", "--timeout-grace", "-1s", "-p", "hang: until the clock cuts it"}, gate: true},
		{name: "plain", args: []string{"--timeout", "0", "-p", "plain: say the answer"}}, // 0: no clock, here or in the engine
		{name: "job-quiet", args: []string{"-p", "job: start the server"}, env: []string{quietJobEndEnv + "=1s"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			llm := newGoldenLLM(t)
			home, ws := shortDir(t), t.TempDir()
			if c.git {
				gitInit(t, ws)
			}
			t.Cleanup(func() { stopDundOf(t, home) }) // the dund this run started, by its pidfile
			cmd := exec.Command(testDun(t), append([]string{"--workspace", ws, "--no-suggest"}, c.args...)...)
			cmd.Dir = ws
			cmd.Env = append(append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1"), c.env...)
			gate := ""
			if c.gate {
				gate = newClockGate(t)
				cmd.Env = append(cmd.Env, clockGateEnv+"="+gate) // the engine dund starts gets it: Create's Env
			}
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
			if c.gate {
				testwait.Until(t, "the first token printed", 0, func() bool { return strings.Contains(errb.String(), "Starting") })
				openClockGate(t, gate)
			}
			_ = cmd.Wait()
			// The quiet job runs on past the run, as standalone's does.
			jobAlive := false
			if m := goldenJobGroup.FindStringSubmatch(errb.String()); m != nil {
				pg, _ := strconv.Atoi(m[1])
				jobAlive = pg > 1 && syscall.Kill(-pg, 0) == nil
			}
			killJobs(errb.String())
			if c.name == "job-quiet" && !jobAlive {
				t.Fatalf("the quiet job did not outlive the run:\n%s", errb.String())
			}
			want, err := os.ReadFile(filepath.Join("testdata", "headless", c.name+".golden"))
			if err != nil {
				t.Fatal(err)
			}
			head, _, _ := strings.Cut(string(want), "--- stderr ---\n")
			got := "exit: " + strconv.Itoa(cmd.ProcessState.ExitCode()) + "\n--- stdout ---\n" + out.String()
			stderr := errb.String()
			if c.name == "tool-diff" && !(strings.Contains(stderr, "dun: changes on branch dun/") && strings.Contains(stderr, "--- untracked ---\nhello.txt")) {
				t.Fatalf("no worktree report:\n%s", stderr)
			}
			if c.name == "timeout" && !strings.Contains(stderr, "ran past its 2s budget (--timeout)") { // the engine's run clock, not this client's
				t.Fatalf("not the engine's cut:\n%s", stderr)
			}
			if c.name == "job-quiet" && !strings.Contains(stderr, "--- all jobs quiet; ending one-shot run ---") {
				t.Fatalf("no quiet end said:\n%s", stderr)
			}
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
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--continue", "-p", "plain: say the answer")
	cmd.Dir = ws
	cmd.Env = append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1")
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	if cmd.ProcessState.ExitCode() != 0 || out.String() != "The answer is 42.\n" ||
		!strings.Contains(errb.String(), "not with --continue yet; this run is standalone") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), errb.String())
	}
}

func TestHeadlessDundCut(t *testing.T) {
	if cut := headlessDundCut([]string{"p", "workspace", "model"}); cut != "" {
		t.Fatalf("carried flags cut: %q", cut)
	}
	if cut := headlessDundCut([]string{"p", "worktree", "media", "timeout", "effort", "no-exec"}); cut != "" {
		t.Fatalf("carried flags cut: %q", cut)
	}
	if cut := headlessDundCut([]string{"p", "continue", "resume", "persist", "step-of"}); cut != "--continue, --resume, --persist, --step-of" {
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

// dundEnvOf is the environment of home's dund, by its pidfile (Linux).
func dundEnvOf(t *testing.T, home string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "dund.pid"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("/proc", strings.TrimSpace(string(b)), "environ"))
	if err != nil {
		t.Skipf("no /proc environ: %v", err)
	}
	return strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
}

func envOf(env []string, k string) (string, bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, k+"="); ok {
			return v, true
		}
	}
	return "", false
}

// A run whose model is its effort's tier's (main has none) starts dund
// with its own key, not the tier provider's: the tier is the engine's
// choice, and dund hands its key to every session. dund carries none of
// the run's routing (DUN_P_DUND).
func TestHeadlessThroughDundStartsDundWithThePreTierKey(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	t.Cleanup(func() { stopDundOf(t, home) })
	cfg := `{"url":"` + llm.srv.URL + `/v1","facets":{"main":{"model":"","effort":"3.5"}},` +
		`"providers":[{"name":"gw","url":"` + llm.srv.URL + `/v1","key":"tier-key"}],"tiers":{"high":{"provider":"gw","model":"m"}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, kv := range headlessEnv(home, llm.srv.URL) {
		if !strings.HasPrefix(kv, "DUN_MODEL=") && !strings.HasPrefix(kv, "DUN_LLM_KEY=") && !strings.HasPrefix(kv, "DUN_URL=") {
			env = append(env, kv)
		}
	}
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--key", "pre-key", "-p", "plain: say the answer")
	cmd.Dir, cmd.Env = ws, append(env, "DUN_P_DUND=1")
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	if cmd.ProcessState.ExitCode() != 0 || !strings.Contains(errb.String(), "(through dund)") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), errb.String())
	}
	denv := dundEnvOf(t, home)
	if k, _ := envOf(denv, "DUN_LLM_KEY"); k != "pre-key" {
		t.Fatalf("dund's DUN_LLM_KEY = %q, want the run's own (pre-key)", k)
	}
	if _, ok := envOf(denv, "DUN_P_DUND"); ok {
		t.Fatal("dund carries DUN_P_DUND")
	}
}

// The engine's exit before the first turn ends is the run's failure, as a
// standalone engine's exit is: exit 1, the reason said, the resume hint
// with the workspace; dund's restart of it does not keep the run going.
func TestHeadlessThroughDundEngineExitFails(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	t.Cleanup(func() { stopDundOf(t, home) })
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "-p", "crash: the engine dies")
	cmd.Dir, cmd.Env = ws, append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1")
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	stderr := errb.String()
	if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(stderr, "dun: the engine exited: ") ||
		!strings.Contains(stderr, "resume with: dun --workspace "+shellQuote(ws)+" --resume ") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), stderr)
	}
}

// --media's image rides the task to the engine, and the engine's own
// flags (--no-exec here) reach it raw: no bash among its tools.
func TestHeadlessThroughDundCarriesMediaAndEngineFlags(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	t.Cleanup(func() { stopDundOf(t, home) })
	img := filepath.Join(ws, "dot.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--no-exec", "--media", img, "-p", "plain: say the answer")
	cmd.Dir, cmd.Env = ws, append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1")
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	stderr := errb.String()
	if cmd.ProcessState.ExitCode() != 0 || !strings.Contains(stderr, "(through dund)") || !llm.sawImage.Load() {
		t.Fatalf("exit %d, the image seen %v, stderr:\n%s", cmd.ProcessState.ExitCode(), llm.sawImage.Load(), stderr)
	}
	if i := strings.Index(stderr, "tools ready: "); i < 0 || strings.Contains(stderr[i:i+strings.IndexByte(stderr[i:], '\n')], "bash") {
		t.Fatalf("--no-exec did not reach the engine:\n%s", stderr)
	}
}

// Every end the run chooses leaves the tree's jobs running, as every
// standalone exit does: here --timeout's cut, the job started before it.
func TestHeadlessThroughDundTimeoutKeepsJobs(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	t.Cleanup(func() { stopDundOf(t, home) })
	gate := newClockGate(t) // the cut once the job runs and the turn waits, whatever the load
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--timeout", "4s", "--timeout-grace", "-1s", "-p", "jobcut: start it, then wait")
	cmd.Dir, cmd.Env = ws, append(append(headlessEnv(home, llm.srv.URL), "DUN_P_DUND=1"), clockGateEnv+"="+gate)
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the turn waiting", 0, func() bool { return strings.Contains(errb.String(), "Waiting") })
	openClockGate(t, gate)
	_ = cmd.Wait()
	stderr := errb.String()
	t.Cleanup(func() { killJobs(stderr) })
	m := goldenJobGroup.FindStringSubmatch(stderr)
	if cmd.ProcessState.ExitCode() != 1 || m == nil || !strings.Contains(stderr, "ran past its 4s budget") {
		t.Fatalf("exit %d, stderr:\n%s", cmd.ProcessState.ExitCode(), stderr)
	}
	if pg, _ := strconv.Atoi(m[1]); pg <= 1 || syscall.Kill(-pg, 0) != nil {
		t.Fatalf("the job did not outlive the cut:\n%s", stderr)
	}
}
