package acp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundcli"
	"github.com/iodesystems/dun/proto"
)

// The bridge and dund (docs/acp.md, "dund's build"). Each link says hello
// first, as the TUI does at attach (internal/tui/upgrade.go,
// checkDundBuild): proto.Hello with this build, and dund's reply names its
// build. The reply's frame says the protocol dund speaks (proto.Version):
// another one, or a dund too old to answer hello, is said to the editor in
// words and nothing more is sent to that dund. A later hello (a reconnect)
// or dund's "restarting" broadcast that shows dund moved to a build that
// is not this one makes the bridge stale: the editor is told to restart
// the agent, and with --exit-on-upgrade the bridge exits once no prompt
// runs.

// errDund is a dund the bridge cannot work with; its text is for the
// person, as the editor shows it.
type errDund struct{ msg string }

func (e *errDund) Error() string { return e.msg }

// errNoAnswer: dund's socket took the connection and no hello reply came
// within helloWait. Not an *errDund: a reconnect goes on trying (dund's
// watchdog restarts a wedged dund within a minute); a session/new or
// session/load says it to the editor (reqErr).
type errNoAnswer struct{ msg string }

func (e *errNoAnswer) Error() string { return e.msg }

func (e *errNoAnswer) reqErr() error {
	return sdk.NewRequestError(-32603, e.msg, map[string]any{"error": e.msg})
}

// helloWait bounds the hello (a variable: tests shorten it).
var helloWait = dundcli.HelloWait

// reqErr is the error as the editor gets it: the text is the JSON-RPC
// message itself, not data under a bare "Internal error", which is all an
// editor may show (JetBrains: "Failed to initialize ACP session. Error:
// Internal error").
func (e *errDund) reqErr() error {
	return sdk.NewRequestError(-32603, e.msg, map[string]any{"error": e.msg})
}

// killLine is how to stop dund (as the TUI says it): the next connection
// starts it again, from the dun binary that connects.
func killLine() string {
	return "kill $(cat " + filepath.Join(dunconfig.DunHome(), "dund.pid") + ")"
}

// hello tells dund this bridge's build and checks the protocol it speaks.
// It returns dund's build, and keeps dund's own commands on the link
// (dundCmds). An *errDund is a dund to stop using; any other
// error is the connection's.
func (l *link) hello(build string) (string, error) {
	since := time.Now()
	ev, err := l.callWithin(helloWait, "", &proto.Hello{Version: build})
	if dundcli.IsTimeout(err) {
		// dund took the connection and says nothing (2026-12-11): said
		// now, as the editor's error, not after the 4 minutes a create
		// may take, by which time the editor has closed the agent ("the
		// connection closed", no reason).
		return "", &errNoAnswer{dundcli.NotAnswering(dunconfig.DunHome(), since).Error()}
	}
	if err != nil {
		if _, ack := ev.Payload.(*proto.Ack); ack {
			// dund answered, and not with hello: a build from before hello.
			return "", &errDund{fmt.Sprintf("dund is an older build that cannot say which protocol it speaks (it answered hello with %q), "+
				"so this dun agent (build %s) does not use it: stop dund (%s) and send the prompt again; "+
				"dund starts again from this build, sessions are kept, a running turn is cut", err, build, killLine())}
		}
		return "", err
	}
	var ve *proto.VersionError
	if err := proto.CheckVersion(ev); errors.As(err, &ve) {
		r, _ := ev.Payload.(*proto.HelloReply)
		dundBuild := "?"
		if r != nil && r.Version != "" {
			dundBuild = r.Version
		}
		return "", &errDund{fmt.Sprintf("dund (build %s) speaks protocol v%d and this dun agent (build %s) speaks v%d: they cannot work together. "+
			"Use one build: if this agent is the newer one, stop dund (%s) and send the prompt again, and dund starts from this build; "+
			"if dund is the newer one, restart the dun agent in the editor (it runs the dun binary its settings name, which must be the new build). "+
			"Sessions are kept", dundBuild, ve.Got, build, proto.Version, killLine())}
	}
	r, ok := ev.Payload.(*proto.HelloReply)
	if !ok {
		return "", &errDund{fmt.Sprintf("dund answered hello with %q, not hello: stop dund (%s) and send the prompt again", ev.Type, killLine())}
	}
	l.dundCmds = r.Commands // dund's own commands (dundcmd.go); none from an older dund
	l.upgrade = r.Upgrade   // the pending upgrade, nil for none (pending.go)
	return r.Version, nil
}

// sameBuild: two builds the bridge does not tell apart. A dev build (go run,
// a test) matches any, as the TUI's check has it.
func sameBuild(a, b string) bool {
	return a == b || a == "dev" || b == "dev"
}

// sawBuild notes the build dund runs, from a hello or a "restarting"
// broadcast. The first is dund's build when the bridge met it; a later one
// that differs from it and from this bridge's build is an upgrade this
// bridge is not part of: each session says so, and the bridge may exit
// (maybeExit).
func (a *Agent) sawBuild(b string) {
	if b == "" {
		return
	}
	a.mu.Lock()
	first := a.dundBuild == ""
	if first {
		a.dundBuild = b
	}
	stale := !first && !sameBuild(b, a.dundBuild) && !sameBuild(b, a.version) && a.newBuild != b
	if stale {
		a.newBuild = b
	}
	sessions := a.list()
	a.mu.Unlock()
	if first {
		if !sameBuild(b, a.version) {
			a.log.Info("acp: dund is another build", "dund", b, "bridge", a.version)
		}
		return
	}
	if !stale {
		return
	}
	a.log.Info("acp: dund moved to a new build", "dund", b, "bridge", a.version, "exit_on_upgrade", a.exitOnUpgrade)
	for _, s := range sessions {
		s.tell(a.upgradeNote(b))
	}
	a.maybeExit()
}

// upgradeNote is what a session says when dund moved to build b.
func (a *Agent) upgradeNote(b string) string {
	n := fmt.Sprintf("[dun] dund now runs build %s; this dun agent is build %s. It goes on working, but what changed in the agent "+
		"reaches this editor only when the agent restarts.", b, a.version)
	if a.exitOnUpgrade {
		return n + " It exits by itself once no prompt is running (--exit-on-upgrade); the editor starts it again, " +
			"and opening this session again resumes it."
	}
	return n + " Restart the dun agent in the editor (or the editor) when convenient: the session is kept, and opening it again resumes it."
}

// list is the sessions; a.mu held.
func (a *Agent) list() []*session {
	out := make([]*session, 0, len(a.sessions))
	for _, s := range a.sessions {
		out = append(out, s)
	}
	return out
}

// exitSettle is how long the bridge stays idle, stale, before it exits:
// the answer to the prompt that just ended is written to the editor first.
var exitSettle = 500 * time.Millisecond

// maybeExit ends Serve when the bridge is stale, --exit-on-upgrade is on,
// and no prompt of any session runs or waits, nor any permission request.
// It checks again after exitSettle, so a prompt that came meanwhile keeps
// it.
func (a *Agent) maybeExit() {
	if !a.exitOnUpgrade || !a.idleStale() {
		return
	}
	time.AfterFunc(exitSettle, func() {
		if a.idleStale() {
			a.exitOnce.Do(func() {
				a.log.Info("acp: exiting for the editor to start the new build", "dund", a.newBuildNow())
				close(a.exit)
			})
		}
	})
}

func (a *Agent) newBuildNow() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.newBuild
}

// idleStale: stale, no editor request in flight, and every session idle.
func (a *Agent) idleStale() bool {
	a.mu.Lock()
	stale := a.newBuild != ""
	busy := a.inflight > 0
	sessions := a.list()
	a.mu.Unlock()
	if !stale || busy {
		return false
	}
	for _, s := range sessions {
		if s.busy() {
			return false
		}
	}
	return true
}

// enter and leave count the editor's requests the bridge is answering.
func (a *Agent) enter() {
	a.mu.Lock()
	a.inflight++
	a.mu.Unlock()
}

func (a *Agent) leave() {
	a.mu.Lock()
	a.inflight--
	a.mu.Unlock()
	a.maybeExit()
}

// busy: a prompt runs or waits, or a permission request is open.
func (s *session) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.prompts) > 0 || s.perm != ""
}

// tell says a note in the session as agent text: at once while a prompt
// runs (the editor shows it in that turn), otherwise at the start of the
// next prompt (an update between turns is shown by some editors and not by
// others).
func (s *session) tell(note string) {
	s.mu.Lock()
	running := len(s.prompts) > 0
	if !running {
		s.held = append(s.held, note)
	}
	s.mu.Unlock()
	if running {
		s.text("\n\n" + note + "\n\n")
	}
}

// sayHeld says the notes tell kept for this prompt.
func (s *session) sayHeld() {
	s.mu.Lock()
	held := s.held
	s.held = nil
	s.mu.Unlock()
	for _, n := range held {
		s.text(n + "\n\n")
	}
}

// goneExe finds the binary named in a spawn that failed for want of it:
// systemd-run's "Failed to find executable <path>: No such file or
// directory" (an engine in a scope of its own), Go's "fork/exec <path>:
// no such file or directory" (a plain one).
var goneExe = regexp.MustCompile(`(?:Failed to find executable |fork/exec )(/[^:]+): [Nn]o such file or directory`)

// explainDundErr is dund's error as the editor gets it. A dund older than
// its own check (dund ExecSpawner.binThere) whose dun was removed under it
// (dun-acp's updater pruned its managed folder, 2026-12-23) says only
// systemd-run's "Failed to find executable"; this says what that means and
// what to do, and keeps dund's words after it. Any other error is as dund
// said it.
func explainDundErr(msg string) string {
	m := goneExe.FindStringSubmatch(msg)
	if m == nil {
		return msg
	}
	if _, err := os.Stat(m[1]); err == nil {
		return msg // there after all: something else failed
	}
	return fmt.Sprintf("dund cannot start this session's engine: the dun it starts engines from, %s, is gone (an update removed it). "+
		"Stop dund (%s) and send the prompt again: dund starts again from this agent's build, sessions are kept. (dund said: %s)", m[1], killLine(), msg)
}
