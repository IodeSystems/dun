package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/proto"
)

// `dun -p` through dund (docs/notes/coordinators-and-asks.md "A'",
// increment 3; docs/sessions-and-dund.md "Client-run sessions"). Opt-in:
// DUN_P_DUND=1. The run starts dund with the one starter (dundcli.Dial),
// creates a client-owned session with this process's environment and dun
// (Create's Env, Exe), sends the task, and feeds the session's events,
// read by the follower dun mcp reads with (sessionFollow), to the same
// printer a standalone run uses (headless.go). It ends at the first
// tree_settled after its first turn: no turn, question, job or child of
// the tree left. Closing the connection ends the session and its tree
// (dund's Stop all). Increment 4 makes it the default and moves --media,
// --worktree's diff report and --docker onto it; until then a run with
// one of them, or a flag dund does not take, stays standalone.

// pClientEnv marks the engine of a run through dund, in Create's Env: its
// main agent's questions are asked in the turn (harness AsksInTurn), as a
// standalone run's, and the printer reads their answers on stdin. In the
// Env, not a flag: the engine is this build (Exe), whatever dund's is.
const pClientEnv = "DUN_P_CLIENT"

// headlessDundWanted: DUN_P_DUND=1 asks for it.
func headlessDundWanted() bool { return os.Getenv("DUN_P_DUND") == "1" }

// headlessDundFlags are the flags a run through dund carries: the TUI's
// engine flags (tui.EngineArgs), the key dund is started with, the task's
// and the run's own. Another set flag keeps the run standalone.
var headlessDundFlags = []string{"p", "workspace", "model", "url", "key", "rag", "no-rag", "no-dir",
	"no-tools", "profile", "outbox", "sandbox", "plan", "conduct", "rephrase", "suggest", "no-suggest", "timeout"}

// headlessDundCut is why a run stays standalone: the flags set that the
// feed does not carry yet, by name; "" when it carries them all.
func headlessDundCut(set []string) string {
	var cut []string
	for _, f := range set {
		if !slices.Contains(headlessDundFlags, f) {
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
	answer  bool // answer mode: the answer on stdout at the end
	key     string
	opts    tui.TuiOpts // its engine flags, as the TUI's (Workspace is the run's)
	noTools bool
	timeout time.Duration // the whole run's (--timeout)
}

// errDundFallback is a run that cannot go through dund (none starts, or
// an older one): the caller runs it standalone.
type errDundFallback struct{ why string }

func (e errDundFallback) Error() string { return e.why }

// runHeadlessDund runs r through dund and returns its exit code; an
// errDundFallback before anything is sent.
func runHeadlessDund(r dundRun) (int, error) {
	conn, err := dundcli.Dial(r.key)
	if err != nil {
		return 0, errDundFallback{"dund did not start: " + err.Error()}
	}
	c := &dundConn{Conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn)}
	defer c.Close() // the session ends with this connection (client-owned)
	ev, err := c.roundTrip(proto.NewCommand("p-hello", &proto.Hello{Version: buildinfo.Version}))
	if err == nil {
		err = proto.CheckVersion(ev)
	}
	if err != nil {
		return 0, errDundFallback{"dund's hello: " + err.Error()}
	}
	if hr, ok := ev.Payload.(*proto.HelloReply); !ok || !proto.HasCap(hr.Caps, proto.CapClientRun) {
		return 0, errDundFallback{"dund runs no client sessions (an older build: no " + proto.CapClientRun + ")"}
	}
	exe, err := os.Executable()
	if err != nil {
		return 0, errDundFallback{err.Error()}
	}
	ev, err = c.roundTrip(proto.NewCommand("p-create", &proto.Create{Workspace: r.opts.Workspace,
		Args: tui.EngineArgs(r.opts), Env: append(os.Environ(), pClientEnv+"=1"), Exe: exe, ClientOwned: true}))
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: dund did not create the session: %v\n", err)
		return 1, nil
	}
	id := ev.Session
	fmt.Fprintf(os.Stderr, "dun: session %s (through dund)\n", id)
	var wmu sync.Mutex // the answers, the interrupt: off the read loop
	send := func(cmd proto.Command) {
		cmd.Session = id
		wmu.Lock()
		defer wmu.Unlock()
		_ = c.enc.Encode(cmd)
	}
	send(proto.NewCommand("", &proto.ClientState{Kind: proto.ClientHeadless}))
	task := proto.NewCommand("p-task", &proto.User{Content: r.task})
	task.Session = id
	wmu.Lock()
	f, err := c.follow(id, 0, "", &task)
	wmu.Unlock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dun: dund: %v\n", err)
		return 1, nil
	}
	pr := newHeadlessPrinter(r.answer, func(a proto.Answer) { send(proto.NewCommand("", &a)) })

	// --timeout and ctrl-c end the connection: dund stops the tree.
	var cut atomic.Value
	end := func(why string) {
		if cut.CompareAndSwap(nil, why) {
			c.Close()
		}
	}
	tm := time.AfterFunc(r.timeout, func() { end(fmt.Sprintf("--timeout %s: the run was cut", r.timeout)) })
	defer tm.Stop()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; ok {
			end(harness.ErrInterrupted.Error())
		}
	}()

	started := false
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
	for {
		ev, ack, err := f.next()
		if err != nil {
			why, _ := cut.Load().(string)
			if why == "" {
				why = "dund closed the connection: " + err.Error()
			}
			return headlessDundFailed(id, why), nil
		}
		if ack {
			if a, ok := ev.Payload.(*proto.Ack); ok && a.Error != "" {
				return headlessDundFailed(id, "dund refused the task: "+a.Error), nil
			}
			continue
		}
		switch x := ev.Payload.(type) {
		case *proto.Ready:
			start(x)
		case *proto.Turn:
			start(nil)
		case *proto.EngineState:
			if x.State == "gave_up" {
				return headlessDundFailed(id, "the engine did not start: "+x.Reason), nil
			}
		case *proto.TreeSettled:
			if pr.over() {
				if why := pr.finish(); why != "" {
					return headlessDundFailed(id, why), nil
				}
				return 0, nil
			}
		}
		pr.see(ev)
	}
}

// headlessDundFailed says why the run failed and how to go on, as a
// standalone run does (the conversation is on disk), and is its code.
func headlessDundFailed(id, why string) int {
	fmt.Fprintf(os.Stderr, "\ndun: resume with: dun --resume %s -p \"<what to do next>\"\n", id)
	fmt.Fprintf(os.Stderr, "dun: %s\n", why)
	return 1
}
