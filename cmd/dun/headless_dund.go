package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

// `dun -p` through dund (docs/notes/coordinators-and-asks.md "A'",
// increment 4; docs/sessions-and-dund.md "Client-run sessions"). The
// default: a run dials a running dund (dundcli.DialRunning) and never
// starts one; with none answering, inside a session (DUN_SESSION,
// DUN_CTL; dund also refuses a client run from a session's process
// tree: proto.ErrClientRunNested), or with DUN_P_DUND=0, it runs
// standalone. It creates a
// client-owned session with this process's environment and dun
// (Create's Env, Exe), sends the task, and feeds the session's events,
// read by the follower dun mcp reads with (sessionFollow), to the same
// printer a standalone run uses (headless.go). It ends at the first
// tree_settled after its first turn: no turn, question, job or child of
// the tree left; its leave ends the session and its tree (dund's Stop
// all), and dund's ack of it is the run's last word. A flag it does not carry (the table in "Client-run
// sessions": --continue, --resume, a spawn's or another mode's) keeps the
// run standalone. --timeout is the engine's run clock
// (headlessDundFlags). Quiet jobs end it as standalone: the
// engine's jobs event says quiet (harness.QuietJobEnd), and dund's tree
// check counts them as nothing left (CapQuietJobs).

// headlessDundWanted: the default. DUN_P_DUND=0 is the way back to a
// standalone run, for one release (remove after v0.28.x). Inside a
// session (an agent's bash: DUN_SESSION or DUN_CTL set) the run is
// standalone: through dund it would be its session's spawn, which the
// folder lock or a spent budget withholds while the parent's turn waits on
// it.
func headlessDundWanted() bool {
	return os.Getenv("DUN_P_DUND") != "0" && os.Getenv("DUN_SESSION") == "" && os.Getenv("DUN_CTL") == ""
}

// headlessDundAsked: DUN_P_DUND=1, set: a run that falls back says why.
// By default a flag that keeps the run standalone says nothing.
func headlessDundAsked() bool { return os.Getenv("DUN_P_DUND") == "1" }

// headlessDundFlags are the flags a run through dund carries: the TUI's
// engine flags (tui.EngineArgs), --key (the engine's DUN_LLM_KEY in
// Create's Env: out of argv, and dund logs no Env), and the task's. Another set flag keeps the run standalone. --timeout and
// --timeout-grace go to the engine: a client run's engine (DUN_P_CLIENT)
// runs them as the run's clock, as standalone (main's runClock): it
// pauses for a question, grants the grace, 0 is none. The engine is the
// client's own build, and the clock's marks (tell the model, cut the
// turn) are the engine's.
var headlessDundFlags = []string{"p", "workspace", "model", "url", "key", "rag", "no-rag", "no-dir",
	"no-tools", "profile", "outbox", "sandbox", "plan", "conduct", "rephrase", "suggest", "no-suggest",
	"timeout", "timeout-grace", "media", "worktree", "docker", "docker-network", "no-exec", "data", "lsp", "no-lsp"}

// headlessDundCarried: the flags a run through dund carries,
// headlessDundFlags and the engine's own (proto.ClientRunFlags).
func headlessDundCarried(f string) bool {
	return slices.Contains(headlessDundFlags, f) || slices.Contains(proto.ClientRunFlags, f)
}

// headlessDundCut is why a run stays standalone: the flags set that the
// feed does not carry yet, by name; "" when it carries them all.
func headlessDundCut(set []string) string {
	var cut []string
	for _, f := range set {
		if !headlessDundCarried(f) {
			cut = append(cut, "--"+f)
		}
	}
	if len(cut) == 0 {
		return ""
	}
	return strings.Join(cut, ", ")
}

// dundRun is a `dun -p` run through dund.
type dundRun struct {
	task    string
	images  []proto.Image // --media's, on the task
	raw     []string      // proto.ClientRunFlags set, as --name=value
	answer  bool          // answer mode: the answer on stdout at the end
	opts    tui.TuiOpts   // its engine flags, as the TUI's (Workspace is the run's)
	noTools bool
	// timeout and grace are --timeout and --timeout-grace: the engine's
	// run clock (headlessDundFlags), from its first turn, as standalone's.
	// The dial and the create are not on it. 0: none.
	timeout, grace time.Duration
	// key is --key, given: the engine's DUN_LLM_KEY (Create's Env).
	key string
}

// helloWait bounds -p's wait for dund's hello reply (dundcli.HelloWait):
// a wedged dund (it accepts, never answers) costs the run that, then it
// runs standalone. A var for the test of it.
var helloWait = dundcli.HelloWait

// createWait bounds -p's wait for the Create's ack. dund acks once the
// engine has named its session: its start slot (unbounded on a busy box)
// and the handshake (dund's own bound, 3 min). Past a minute a standalone
// run starts sooner than the queue ahead of it; a session made after the
// run gave up ends with its connection (conn.own). A var for the test.
var createWait = time.Minute

// runEnv is the engine's environment: this process's, with key as
// DUN_LLM_KEY when --key gave one.
func runEnv(env []string, key string) []string {
	if key == "" {
		return env
	}
	env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, "DUN_LLM_KEY=") })
	return append(env, "DUN_LLM_KEY="+key)
}

// errDundFallback is a run that cannot go through dund (none answers, an
// older one, an upgrade pending): the caller runs it standalone. say: the
// caller says why on stderr (a failure, not an expected fallback).
type errDundFallback struct {
	why string
	say bool
}

func (e errDundFallback) Error() string { return e.why }

// runHeadlessDund runs r through dund and returns its exit code; an
// errDundFallback before anything is sent.
func runHeadlessDund(r dundRun) (int, error) {
	// ctrl-c ends the run: the dial and the create too. Once the session
	// is up ctrl-c ends it, and the connection after its ack. --timeout is
	// the engine's run clock only: it starts at the turn, as standalone's,
	// so a slow start on a busy box spends none of it.
	var cut atomic.Value
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cutC := ctx.Done()
	end := func(why string) {
		if cut.CompareAndSwap(nil, why) {
			cancel()
		}
	}
	// The first ctrl-c ends the run (the session's end is waited for);
	// a second closes the connection.
	var conns atomic.Pointer[dundConn]
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		for n := 0; ; n++ {
			if _, ok := <-sig; !ok {
				return
			}
			if n == 0 {
				end(harness.ErrInterrupted.Error())
			} else if c := conns.Load(); c != nil {
				c.Close()
			}
		}
	}()
	cutWhy := func() string { why, _ := cut.Load().(string); return why }

	type dialed struct {
		conn net.Conn
		err  error
	}
	dc := make(chan dialed, 1)
	go func() {
		conn, err := dundcli.DialRunning() // never a start: a dund outlives its starter
		dc <- dialed{conn, err}
	}()
	var conn net.Conn
	select {
	case d := <-dc:
		if d.err != nil {
			return 0, errDundFallback{why: "no dund answers: " + d.err.Error()}
		}
		conn = d.conn
	case <-cutC:
		go func() { // a dial that lands after the cut is closed
			if d := <-dc; d.conn != nil {
				d.conn.Close()
			}
		}()
		fmt.Fprintf(os.Stderr, "dun: %s (dialing dund)\n", cutWhy())
		return 1, nil
	}
	c := &dundConn{Conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}
	conns.Store(c)
	defer c.Close()                                            // the session ends with this connection (client-owned), if it did not already
	stopBefore := context.AfterFunc(ctx, func() { c.Close() }) // the hello and the create
	ev, err := c.roundTripWithin(proto.NewCommand("p-hello", &proto.Hello{Version: buildinfo.Version}), helloWait)
	if dundcli.IsTimeout(err) {
		err = fmt.Errorf("no answer in %s", helloWait)
	}
	if err == nil {
		err = proto.CheckVersion(ev)
	}
	if why := cutWhy(); why != "" {
		fmt.Fprintf(os.Stderr, "dun: %s (dund's hello)\n", why)
		return 1, nil
	}
	if err != nil {
		return 0, errDundFallback{why: "dund's hello: " + err.Error(), say: true}
	}
	if hr, ok := ev.Payload.(*proto.HelloReply); !ok || !proto.HasCap(hr.Caps, proto.CapClientRun) {
		return 0, errDundFallback{why: "dund runs no client sessions (an older build: no " + proto.CapClientRun + ")"}
	} else if !proto.HasCap(hr.Caps, proto.CapQuietJobs) {
		return 0, errDundFallback{why: "dund does not end a run on quiet jobs (an older build: no " + proto.CapQuietJobs + ")"}
	} else if hr.Upgrade != nil { // dund refuses the create (ErrClientRunUpgrade), or drains before it
		return 0, errDundFallback{why: proto.ErrClientRunUpgrade}
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, errDundFallback{why: err.Error(), say: true}
	}
	ev, err = c.roundTripWithin(proto.NewCommand("p-create", &proto.Create{Workspace: r.opts.Workspace,
		Args: append(append(tui.EngineArgs(r.opts), "--timeout="+r.timeout.String(), "--timeout-grace="+r.grace.String()), r.raw...),
		Env:  runEnv(os.Environ(), r.key), Exe: exe, ClientOwned: true}), createWait)
	if why := cutWhy(); why != "" {
		fmt.Fprintf(os.Stderr, "dun: %s (creating the session)\n", why)
		return 1, nil
	}
	if dundcli.IsTimeout(err) {
		return 0, errDundFallback{why: fmt.Sprintf("dund's create: no answer in %s", createWait), say: true}
	}
	if err != nil && (err.Error() == proto.ErrClientRunUpgrade || err.Error() == proto.ErrClientRunNested || err.Error() == proto.ErrServiceClosing) {
		return 0, errDundFallback{why: err.Error()}
	}
	if errors.Is(err, io.EOF) { // dund closed before the ack: an upgrade's drain, a restart. The session, if made, ended with the connection
		return 0, errDundFallback{why: "dund closed the connection at the create (restarting)"}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: dund did not create the session: %v\n", err)
		return 1, nil
	}
	if !stopBefore() { // a cut after the check above closed the connection
		fmt.Fprintf(os.Stderr, "dun: %s (creating the session)\n", cutWhy())
		return 1, nil
	}
	id := ev.Session
	fmt.Fprintf(os.Stderr, "dun: session %s (through dund)\n", id)
	var wmu sync.Mutex // the answers, the leave: off the read loop
	send := func(cmd proto.Command) {
		cmd.Session = id
		wmu.Lock()
		defer wmu.Unlock()
		_ = c.enc.Encode(cmd)
	}
	send(proto.NewCommand("", &proto.ClientState{Kind: proto.ClientHeadless}))
	task := proto.NewCommand("p-task", &proto.User{Content: r.task, Images: r.images})
	task.Session = id
	wmu.Lock()
	f, err := c.follow(id, 0, "", &task)
	wmu.Unlock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: dund: %v\n", err)
		return 1, nil
	}
	pr := newHeadlessPrinter(r.answer, func(a proto.Answer) { send(proto.NewCommand("", &a)) })
	failed := func(why string) int { return headlessDundFailed(id, r.opts.Workspace, r.opts.Worktree, why) }

	// The session's end: a leave, which dund acks once it has ended it, so
	// a resume right after finds it closed. Bounded by the connection: a
	// second ctrl-c closes it. KeepJobs on every end the run chooses (its
	// good end, a failure, ctrl-c, --timeout's cut): the tree's background
	// jobs run on, as every standalone run's exit leaves them. Only a
	// connection dropped (this process died) ends with Stop all.
	leaving := atomic.Bool{}
	leave := func() {
		if leaving.CompareAndSwap(false, true) {
			send(proto.NewCommand(leaveCID, &proto.Leave{KeepJobs: true}))
			// dund's end of the session waits on the engine's stop-all
			// answer at most TreeStopWait; past that and a grace, the
			// connection's close ends it.
			_ = c.SetReadDeadline(time.Now().Add(proto.TreeStopWait + leaveGrace))
		}
	}
	go func() {
		<-cutC
		leave() // dund stops the tree, then acks
	}()

	code, outcome := -1, ""
	started := false
	moving := false           // a move to a new engine (EngineState.Move), until its start
	quietJobs := false        // the session's own jobs run, quiet (Jobs.Quiet): the settle is their quiet end
	var tree *proto.Workspace // --worktree's: its changes are said at a good end, as standalone
	start := func(rd *proto.Ready) {
		if started {
			return
		}
		started = true
		if rd != nil {
			headlessTools(os.Stderr, rd.Tools, rd.Servers, r.noTools)
		}
		fmt.Fprintf(os.Stderr, "\ntask: %s\n\n", r.task)
	}
	finish := func(c int, why string) {
		if code < 0 {
			code, outcome = c, why
			leave()
		}
	}
	for {
		ev, ack, err := f.next()
		if err != nil {
			if code >= 0 { // the connection after the end: as decided
				return endedCode(code, outcome, failed), nil
			}
			why := cutWhy()
			if why == "" {
				why = "dund closed the connection: " + err.Error()
			}
			return failed(why), nil
		}
		if ack {
			if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
				finish(1, "dund refused the task: "+a.Error)
			}
			continue
		}
		if ev.Re == leaveCID {
			if code < 0 { // a cut: dund ended the session
				code, outcome = 1, cutWhy()
			}
			return endedCode(code, outcome, failed), nil
		}
		if code >= 0 {
			continue // ending: the leave's ack is the last word
		}
		switch x := ev.Payload.(type) {
		case *proto.Ready:
			start(x)
		case *proto.Turn:
			start(nil)
		case *proto.EngineState:
			switch {
			case x.Move:
				moving = true
			case x.State == "started":
				moving = false
			case moving && x.State == "stopped": // the moved engine's exit
			case x.State == "start_failed":
				// A run waits on no later start: it ends; dund keeps the
				// message queued for the next one, which a resume makes.
				finish(1, startFailedWhy(x.Reason, id))
			case x.State == "gave_up":
				finish(1, "the engine did not start: "+x.Reason)
			case cutWhy() == "" && !pr.over() && (x.State == "restarting" || x.State == "stopped" || x.State == "stopping"):
				// Before its first turn ended: a crash, or a stop, is the
				// run's end, as a standalone engine's exit is.
				why := x.Reason
				if why == "" {
					why = x.State
				}
				finish(1, "the engine exited: "+why)
			}
		case *proto.Workspace:
			if r.opts.Worktree && x.Branch != "" && filepath.Clean(x.Path) != filepath.Clean(r.opts.Workspace) && tree == nil {
				tree = x
				fmt.Fprintf(os.Stderr, "dun: worktree %s (branch %s)\n", x.Path, x.Branch)
			}
		case *proto.Jobs:
			quietJobs = x.Quiet && slices.ContainsFunc(x.Jobs, func(j proto.JobInfo) bool { return j.State == "running" })
		case *proto.TreeSettled:
			if pr.over() && quietJobs {
				fmt.Fprintf(os.Stderr, "\n--- all jobs quiet; ending one-shot run ---\n") // as a standalone run's (headlessPrinter)
			}
			if pr.over() {
				if why := pr.finish(); why != "" {
					finish(1, why)
				} else {
					worktreeReport(tree)
					finish(0, "")
				}
			}
		}
		if code < 0 {
			pr.see(ev)
		}
	}
}

// worktreeReport says the changes in a --worktree run's worktree, as a
// standalone run does at its end (main).
func worktreeReport(w *proto.Workspace) {
	if w == nil {
		return
	}
	if d := strings.TrimSpace(harness.WorktreeDiff(w.Path)); d != "" {
		fmt.Fprintf(os.Stderr, "\ndun: changes on branch %s (worktree %s):\n%s\n", w.Branch, w.Path, textfmt.Clip(d, 4000))
	} else {
		fmt.Fprintf(os.Stderr, "\ndun: no file changes. remove the worktree with: git worktree remove %s\n", w.Path)
	}
}

// leaveCID is the run's leave: its ack is the session's end.
const leaveCID = "p-leave"

// leaveGrace is how long past proto.TreeStopWait the run waits for its
// leave's ack: dund's stop of the engine and its save.
const leaveGrace = 30 * time.Second

// endedCode is the run's code once its session ended: 0, or the failure
// said.
func endedCode(code int, why string, failed func(string) int) int {
	if code == 0 {
		return 0
	}
	return failed(why)
}

// resumeHint is a failed -p run's "resume with" line. The transcript is
// keyed by the workspace (harness.SessionFile), worktree or not; a
// --worktree run's resume takes --worktree too, so the engine reuses the
// worktree its edits are in (harness.ReuseWorktree), not the folder.
func resumeHint(ws, how string, worktree bool) string {
	wt := ""
	if worktree {
		wt = " --worktree"
	}
	return fmt.Sprintf("dun: resume with: dun --workspace %s %s%s -p \"<what to do next>\"\n", shellQuote(ws), how, wt)
}

// shellQuote is s as one shell word.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+:@%") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// headlessDundFailed says why the run failed and how to go on, as a
// standalone run does (the conversation is on disk), and is its code.
func headlessDundFailed(id, ws string, worktree bool, why string) int {
	fmt.Fprint(os.Stderr, "\n"+resumeHint(ws, "--resume "+id, worktree))
	fmt.Fprintf(os.Stderr, "dun: %s\n", why)
	return 1
}

// startFailedWhy is a run's end on a start that failed: dund saved the
// message, and a resume of the session delivers it.
func startFailedWhy(reason, id string) string {
	return "the engine did not start: " + strings.TrimRight(strings.TrimSpace(reason), ". \t\n") +
		". The message is saved; `dun --resume " + id + "` resumes it."
}
