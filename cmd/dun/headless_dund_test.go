package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// `dun -p` through dund (the default) keeps the scripting contract: the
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
			startHeadlessDund(t, home, llm.srv.URL) // -p dials a running one; it never starts one
			cmd := exec.Command(testDun(t), append([]string{"--workspace", ws, "--no-suggest"}, c.args...)...)
			cmd.Dir = ws
			cmd.Env = append(headlessEnv(home, llm.srv.URL), c.env...)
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
// so when DUN_P_DUND=1 asked for dund; the run is a standalone run's.
func TestHeadlessThroughDundCut(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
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
		"DUN_URL="+url+"/v1", "DUN_MODEL=m", "DUN_LLM_KEY=k", "DUN_CHILD=", "DUN_DUND=",
		"DUN_SESSION=", "DUN_SESSION_ID=", "DUN_SESSION_TOKEN=", "DUN_CTL=") // not inside a session: that runs standalone
}

// startHeadlessDund runs a dund for home, as the person's would be, and
// waits for its socket: a -p run dials it, never starts one. Cleanup
// stops it by its own handle.
func startHeadlessDund(t *testing.T, home, url string) {
	t.Helper()
	logf, err := os.Create(filepath.Join(home, "dund.test.log"))
	if err != nil {
		t.Fatal(err)
	}
	d := exec.Command(testDun(t), "dund", "--home", home, "serve")
	d.Env, d.Stdout, d.Stderr = headlessEnv(home, url), logf, logf
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = d.Wait(); logf.Close(); close(exited) }()
	t.Cleanup(func() {
		_ = d.Process.Signal(syscall.SIGTERM) // this test's own dund, by its handle
		select {
		case <-exited:
		case <-time.After(30 * time.Second): // testlint:timer a stop grace before a kill in cleanup, not a failure
			_ = d.Process.Kill()
			<-exited
		}
	})
	sock := dundcli.Socket(home)
	testwait.Until(t, "dund to listen at "+sock, 0, func() bool {
		c, err := net.Dial("unix", sock)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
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
	startHeadlessDund(t, home, llm.srv.URL)
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "-p", "crash: the engine dies")
	cmd.Dir, cmd.Env = ws, headlessEnv(home, llm.srv.URL)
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
	startHeadlessDund(t, home, llm.srv.URL)
	img := filepath.Join(ws, "dot.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--no-exec", "--media", img, "-p", "plain: say the answer")
	cmd.Dir, cmd.Env = ws, headlessEnv(home, llm.srv.URL)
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
	startHeadlessDund(t, home, llm.srv.URL)
	gate := newClockGate(t) // the cut once the job runs and the turn waits, whatever the load
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--timeout", "4s", "--timeout-grace", "-1s", "-p", "jobcut: start it, then wait")
	cmd.Dir, cmd.Env = ws, append(headlessEnv(home, llm.srv.URL), clockGateEnv+"="+gate)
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

// Standalone, said nothing, when no dund answers (a -p never starts one:
// no dund.pid after), inside a session (an agent's bash: its -p would be
// the session's spawn), with DUN_P_DUND=0 (the way back, one release),
// and with a flag the feed does not carry.
func TestHeadlessStandaloneWithoutDund(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun on a fake model")
	}
	t.Parallel()
	for _, c := range []struct {
		name string
		dund bool // a dund answers
		env  []string
		args []string
	}{
		{name: "no dund answers"},
		{name: "inside a session", dund: true, env: []string{"DUN_SESSION=s1", "DUN_CTL=/nowhere"}},
		{name: "DUN_P_DUND=0", dund: true, env: []string{"DUN_P_DUND=0"}},
		{name: "--continue", dund: true, args: []string{"--continue"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			llm := newGoldenLLM(t)
			home, ws := shortDir(t), t.TempDir()
			if c.dund {
				startHeadlessDund(t, home, llm.srv.URL)
			}
			cmd := exec.Command(testDun(t), append(append([]string{"--workspace", ws, "--no-suggest"}, c.args...), "-p", "plain: say the answer")...)
			cmd.Dir, cmd.Env = ws, append(headlessEnv(home, llm.srv.URL), c.env...)
			var out, errb syncBuf
			cmd.Stdout, cmd.Stderr = &out, &errb
			_ = cmd.Run()
			stderr := errb.String()
			if cmd.ProcessState.ExitCode() != 0 || out.String() != "The answer is 42.\n" ||
				strings.Contains(stderr, "through dund") || strings.Contains(stderr, "standalone") {
				t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), stderr)
			}
			if _, err := os.Stat(filepath.Join(home, "dund.pid")); !c.dund && err == nil {
				t.Fatal("a -p started a dund")
			}
		})
	}
}

// A -p in a session's bash runs standalone in the same folder and
// finishes: through dund it would be the session's spawn, held by the
// folder lock while this turn waits on it. Its env says the session (the
// client stays standalone), or, under env -i, says nothing: dund finds
// the session by the process tree and refuses the create
// (proto.ErrClientRunNested), and the client runs standalone, silent.
func TestHeadlessNestedRunsStandalone(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	for _, envI := range []bool{false, true} {
		t.Run("env -i "+strconv.FormatBool(envI), func(t *testing.T) {
			t.Parallel()
			llm := newGoldenLLM(t)
			home, ws := shortDir(t), t.TempDir()
			startHeadlessDund(t, home, llm.srv.URL)
			inner := shellQuote(testDun(t)) + " --workspace " + shellQuote(ws) + " --no-suggest -p 'plain: inner' 2>&1"
			if envI { // no session marker: only what the run needs (the task is one line)
				pre := "env -i"
				for _, kv := range append(headlessEnv(home, llm.srv.URL), "PATH="+os.Getenv("PATH")) {
					k, v, _ := strings.Cut(kv, "=")
					need := strings.HasPrefix(k, "DUN_") || strings.HasPrefix(k, "GIT_") || slices.Contains([]string{"PATH", "HOME", "XDG_RUNTIME_DIR", "RAGLIT_ROOT"}, k)
					if need && v != "" && !strings.ContainsRune(v, '\n') && !strings.HasPrefix(k, "DUN_SESSION") && k != "DUN_CTL" {
						pre += " " + shellQuote(kv)
					}
				}
				inner = pre + " " + inner
			}
			cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "-p", "nested: "+inner)
			cmd.Dir, cmd.Env = ws, headlessEnv(home, llm.srv.URL)
			var out, errb syncBuf
			cmd.Stdout, cmd.Stderr = &out, &errb
			_ = cmd.Run()
			stderr := errb.String()
			// One session through dund, the outer: the inner's stderr, in its
			// tool result, names none and says nothing of the fallback.
			if cmd.ProcessState.ExitCode() != 0 || strings.Count(stderr, "(through dund)") != 1 ||
				!strings.Contains(out.String(), "The answer is 42.") || strings.Contains(out.String()+stderr, "standalone") {
				t.Fatalf("exit %d, stdout %q, stderr:\n%s", cmd.ProcessState.ExitCode(), out.String(), stderr)
			}
		})
	}
}

// --key is the run's key: the engine dund starts gets it as DUN_LLM_KEY
// in Create's Env (never argv), with none in the run's environment.
func TestHeadlessThroughDundCarriesKey(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dun and its dund on a fake model")
	}
	t.Parallel()
	llm := newGoldenLLM(t)
	home, ws := shortDir(t), t.TempDir()
	startHeadlessDund(t, home, llm.srv.URL)
	cmd := exec.Command(testDun(t), "--workspace", ws, "--no-suggest", "--key", "k-run", "-p", "plain: say the answer")
	cmd.Dir = ws
	for _, kv := range headlessEnv(home, llm.srv.URL) {
		if !strings.HasPrefix(kv, "DUN_LLM_KEY=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var out, errb syncBuf
	cmd.Stdout, cmd.Stderr = &out, &errb
	_ = cmd.Run()
	if _, ok := llm.keys.Load("k-run"); cmd.ProcessState.ExitCode() != 0 || !ok || !strings.Contains(errb.String(), "(through dund)") {
		t.Fatalf("exit %d, the key seen %v, stderr:\n%s", cmd.ProcessState.ExitCode(), ok, errb.String())
	}
}

// wedgeDund listens at home's dund socket and answers each command with
// reply's event (nil: no answer; a nil Event payload closes the
// connection).
func wedgeDund(t *testing.T, home string, reply func(proto.Command) (proto.Event, bool)) {
	t.Helper()
	ln, err := net.Listen("unix", dundcli.Socket(home))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
			go func() {
				dec, enc := json.NewDecoder(c), json.NewEncoder(c)
				for {
					var cmd proto.Command
					if dec.Decode(&cmd) != nil {
						return
					}
					ev, ok := reply(cmd)
					if !ok {
						continue // wedged: it never answers
					}
					if ev.Payload == nil {
						c.Close()
						return
					}
					ev.Re = cmd.CID
					_ = enc.Encode(ev)
				}
			}()
		}
	}()
}

// The run falls back to standalone before anything is sent: a dund that
// accepts and never answers the hello (said, after helloWait), or the
// create (said, after createWait), one with an upgrade pending (by the
// hello), one that closes at the create (an upgrade's drain), one shutting
// down. In process: DUN_HOME is the test's.
func TestHeadlessDundFallsBack(t *testing.T) {
	oldH, oldC := helloWait, createWait
	helloWait, createWait = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { helloWait, createWait = oldH, oldC })
	caps := []string{proto.CapClientRun, proto.CapQuietJobs}
	// atCreate answers the hello, then the create as create says.
	atCreate := func(create func() (proto.Event, bool)) func(proto.Command) (proto.Event, bool) {
		return func(cmd proto.Command) (proto.Event, bool) {
			if cmd.Type == proto.TypeOf(&proto.Hello{}) {
				return proto.NewEvent(&proto.HelloReply{Version: "t", Caps: caps}), true
			}
			return create()
		}
	}
	for _, c := range []struct {
		name  string
		reply func(proto.Command) (proto.Event, bool)
		why   string
		say   bool
	}{
		{"wedged", func(proto.Command) (proto.Event, bool) { return proto.Event{}, false }, "dund's hello: no answer in 100ms", true},
		{"upgrade pending", func(proto.Command) (proto.Event, bool) {
			return proto.NewEvent(&proto.HelloReply{Version: "t", Caps: caps, Upgrade: &proto.UpgradeStatus{}}), true
		}, proto.ErrClientRunUpgrade, false},
		{"closed at the create", atCreate(func() (proto.Event, bool) { return proto.Event{}, true }),
			"dund closed the connection at the create (restarting)", false},
		{"create unanswered", atCreate(func() (proto.Event, bool) { return proto.Event{}, false }),
			"dund's create: no answer in 100ms", true},
		{"shutting down", atCreate(func() (proto.Event, bool) { return proto.NewEvent(&proto.Ack{Error: proto.ErrServiceClosing}), true }),
			proto.ErrServiceClosing, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := shortDir(t)
			t.Setenv("DUN_HOME", home)
			wedgeDund(t, home, c.reply)
			_, err := runHeadlessDund(dundRun{task: "x", opts: tui.TuiOpts{Workspace: t.TempDir()}})
			var fb errDundFallback
			if !errors.As(err, &fb) || fb.why != c.why || fb.say != c.say {
				t.Fatalf("not the fallback: %#v", err)
			}
		})
	}
}

func TestRunEnv(t *testing.T) {
	if got := runEnv([]string{"A=1", "DUN_LLM_KEY=old"}, "new"); strings.Join(got, " ") != "A=1 DUN_LLM_KEY=new" {
		t.Errorf("with --key: %q", got)
	}
	if got := runEnv([]string{"A=1"}, ""); strings.Join(got, " ") != "A=1" {
		t.Errorf("without: %q", got)
	}
}

// A --worktree run's resume hint takes --worktree: the transcript is the
// workspace's, and the resume reuses the worktree its edits are in.
func TestResumeHint(t *testing.T) {
	if got := resumeHint("/w s", "--resume 1", true); got != `dun: resume with: dun --workspace '/w s' --resume 1 --worktree -p "<what to do next>"`+"\n" {
		t.Errorf("worktree: %q", got)
	}
	if got := resumeHint("/w", "--continue", false); got != `dun: resume with: dun --workspace /w --continue -p "<what to do next>"`+"\n" {
		t.Errorf("plain: %q", got)
	}
}

// A run whose engine did not start says why, that the message is saved,
// and the command that resumes it.
func TestHeadlessStartFailedSaysHowToResume(t *testing.T) {
	got := startFailedWhy("no such binary.", "20261230-090000")
	want := "the engine did not start: no such binary. The message is saved; `dun --resume 20261230-090000` resumes it."
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
