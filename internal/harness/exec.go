package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/proc"
)

// envInt reads an integer from the environment, falling back to fallback.
func envInt(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	_, err := strconv.Atoi(fallback)
	if err == nil {
		return fallback
	}
	return "0"
}

// Isolation, tier 2 — the exec tool.
//
// None of the built-in MCP servers runs arbitrary commands, but a coding
// agent must build/test/git. exec
// is that command-runner. The DANGEROUS part — running model-authored commands —
// is contained by a Docker container (DockerExec); HostExec is the escape hatch
// for a trusted/throwaway environment. Either way the command runs against the
// session's worktree, so it sees the agent's edits.

// ExecBackend runs a shell command against the workspace.
//
// w, when non-nil, receives combined stdout+stderr AS IT ARRIVES — that is the
// only way a caller can watch a command that has not finished (see bgjob.go).
// The same bytes are always in the returned ExecResult; w is a tee, not a
// replacement.
type ExecBackend interface {
	Run(ctx context.Context, command string, w io.Writer) ExecResult
}

// StdinExec is an ExecBackend that can open a stdin FIFO for a command, so
// the model can feed it input (ssh-copy-id, an interactive prompt). Only the
// persistent shell does this; a stateless backend gives every command its own
// process and has no pipe to hand over.
type StdinExec interface {
	// SetStdinPath points the next command's stdin at the FIFO at path
	// ("" restores /dev/null). Called before Run; the shell's script
	// redirect reads from it.
	SetStdinPath(path string)
}

// ExecResult is one command's outcome. It exists because the outcome used to be
// a STRING, and "did it fail?" was therefore `strings.Contains(out, "[exit:")`
// — which a command that merely PRINTS that marker turns into a false failure,
// and which reads as a silent PASS anywhere the marker gets lost. The exit code
// is the fact; the marker is now only a rendering of it.
type ExecResult struct {
	// Output is combined stdout+stderr, verbatim.
	Output string
	// Code is the process exit status. 0 is success; -1 means it never ran, or
	// was killed by a signal.
	Code int
	// Err carries a spawn failure (binary missing, bad cwd) that has no exit
	// status of its own.
	Err string
	// Killed says who ended the command and when ("killed by the user after
	// 12s"), for a job stopped on request (bgkill.go). Set, it is the verdict:
	// the command did not fail on its own.
	Killed string
}

// Failed is the question every caller actually asks.
func (r ExecResult) Failed() bool { return r.Code != 0 || r.Err != "" || r.Killed != "" }

// Render is the model-facing form: the output, plus an "[exit: …]" line when
// something went wrong. The marker stays because the model reads it, not
// because anything parses it any more.
func (r ExecResult) Render() string {
	if !r.Failed() {
		return r.Output
	}
	s := r.Output
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	switch {
	case r.Killed != "":
		s += fmt.Sprintf("[exit: %s]", r.Killed)
	case r.Err != "":
		s += fmt.Sprintf("[exit: %s]", r.Err)
	default:
		s += fmt.Sprintf("[exit: status %d]", r.Code)
	}
	return s
}

// renderForeground is a finished foreground exec's result: Render, and a
// word when the command printed nothing. An empty result read as a pass:
// full5 break-filter-js-from-html (2026-11-07) ran a test script that
// printed nothing, got "", and took it as passing. Not for job logs.
// The exit line stays the last line, where the TUI reads it.
func renderForeground(r ExecResult) string {
	if strings.TrimSpace(r.Output) != "" {
		return r.Render()
	}
	if !r.Failed() {
		return "(no output; exit 0)"
	}
	r.Output = "(no output)"
	return r.Render()
}

// execInlineMax is how much of a foreground result reaches the model.
//
// Background jobs have had this since the day they were written: stream to a
// file, hand the model a bounded tail and the path. The foreground path never
// did, and one `cat` of a 252 KB log put 255,720 characters — about 64k tokens
// — into the window, to answer a question whose answer was "30". Every turn
// after that paid for it again.
//
// The cap is generous on purpose: the model ASKED for this output, so the
// budget is "enough to work with" rather than "enough to notice something went
// wrong". What does not fit is still on disk and grep-able, which is the same
// bargain jobs already offers for a long build.
const execInlineMax = 20000

// execHeadShare is how much of the budget goes to the START of the output. A
// failure is at the bottom — that is why tailOf keeps the end — but a listing,
// a file, or a help text is useful from the top, and the foreground path sees
// both. So both ends survive and the middle is what goes.
const execHeadShare = 3

// capExecOutput bounds one foreground result, spilling the whole thing to a
// file the model can grep. Applied AFTER Render, so the "[exit: …]" verdict —
// which lives at the end — is inside the tail that is kept.
func capExecOutput(out, command string, spill func(command, output string) string) string {
	return capExecOutputAs(out, command, spill, "file_read")
}

// CapExecOutput is the foreground clip in dun's words, for output dun ran
// on the model's behalf outside a tool call (dund's loop gates).
func CapExecOutput(out, command string, spill func(command, output string) string) string {
	return capExecOutputAs(out, command, spill, toolRead)
}

// capExecOutputAs is capExecOutput whose note names read, the read tool
// (dun's is read).
func capExecOutputAs(out, command string, spill func(command, output string) string, read string) string {
	if len(out) <= execInlineMax {
		return out
	}
	head := execInlineMax / execHeadShare
	tail := execInlineMax - head
	// Cut on line boundaries: half a line is not something the model can act on,
	// and it reads as corruption rather than as truncation.
	//
	// Output with no newlines in reach — a minified JSON blob, a base64 payload,
	// one enormous line — falls back to a byte cut, which must still land on a
	// RUNE boundary or the result is invalid UTF-8: corruption of a different
	// kind, and one that can break the transport rather than merely read badly.
	h := safeCut(out[:head])
	if i := strings.LastIndexByte(h, '\n'); i > 0 {
		h = h[:i+1]
	}
	t := safeCutFront(out[len(out)-tail:])
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	elided := len(out) - len(h) - len(t)

	where := "the rest was not saved"
	if spill != nil {
		if path := spill(command, out); path != "" {
			// A PATH in the session's isolation tmp (isotmp.go): the same file
			// on the host and, mounted at its own path, under --docker. It used
			// to be a ref read with read_saved, because the host path it named
			// then did not exist inside the container.
			//
			// And advise only what can WORK here. On output with no lines to
			// speak of, grep and line ranges all hand back the single line
			// that was the problem; paging by byte offset is the only way in.
			if longestLine(out) > execInlineMax {
				where = fmt.Sprintf("saved to %s — ONE long line, so grep and line ranges cannot reach into it: "+
					"page it with %s({path:%q, at:0}); each page names the next at", path, read, path)
			} else {
				where = fmt.Sprintf("saved to %s — read it with %s({path:%q, grep:\"…\"}), or a line range "+
					"(offset:-50 is the end)", path, read, path)
			}
		}
	}
	return fmt.Sprintf("%s\n…[%d characters elided — %s]…\n%s", h, elided, where, t)
}

// longestLine is how the clip decides whether line-based advice is honest.
func longestLine(s string) int {
	longest, start := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			if i-start > longest {
				longest = i - start
			}
			start = i + 1
		}
	}
	if len(s)-start > longest {
		longest = len(s) - start
	}
	return longest
}

// safeCut trims a trailing partial rune.
func safeCut(s string) string {
	for len(s) > 0 && !utf8.ValidString(s[len(s)-1:]) {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != utf8.RuneError || size != 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// safeCutFront trims a leading partial rune.
func safeCutFront(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError || size != 1 {
			break
		}
		s = s[1:]
	}
	return s
}

// shellFlags is how every command is run: NON-LOGIN and NON-INTERACTIVE.
//
// It used to be `-lc`. A login shell sources the operator's profile, which
// means the agent's commands inherit whatever that human's dotfiles happen to
// set — and one of those was EDITOR=vim, which is how `git rebase --continue`
// came to sit on a vim prompt for ten minutes inside `go test`. The agent is
// not that person's interactive session: it must not pick up their aliases,
// their prompt hooks, their PATH edits, or their editor, because none of it is
// reproducible on another machine and all of it can block.
//
// The cost is real and accepted: a tool the operator installed only via their
// profile will not be found. That is the correct failure — it says so, once,
// instead of behaving differently for every user.
const shellFlags = "-c"

// HostExec runs commands on the host, in dir. Use only for a trusted or
// throwaway workspace — there is no sandbox.
type HostExec struct {
	Dir string
	Env []string // added to the command's environment (DUN_HARNESS)
	// Live is asked at every command for values that change mid-session
	// (liveEnv: DUN_MODEL_ID, DUN_EFFORT); nil adds none.
	Live func() []string
}

// pgidKey carries a job's "here is my process group" callback in the context
// a command runs under: a host backend calls it once the group exists, so the
// job can be inspected (internal/procstat). A command not run as a job has
// none, and nothing is called.
type pgidKey struct{}

func withPGIDSink(ctx context.Context, f func(pgid int)) context.Context {
	return context.WithValue(ctx, pgidKey{}, f)
}

func notePGID(ctx context.Context, pgid int) {
	if f, ok := ctx.Value(pgidKey{}).(func(int)); ok && pgid > 0 {
		f(pgid)
	}
}

// noMCPToken blanks dund's mcp token (docs/mcpx-protocol.md "Roles") in a
// model's command: it is the person's, and the environment dun runs in may
// hold it. Docker passes only what it is given, so has none to blank.
const noMCPToken = "DUN_MCP_TOKEN="

func (h HostExec) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	cmd := exec.CommandContext(ctx, "sh", shellFlags, command)
	cmd.Dir = h.Dir
	// Model-authored commands run git, ssh and friends. None of them may reach
	// dun's terminal — see internal/proc. killGroup is also what makes the deadline
	// bite: it kills the whole process group, not just the `sh` that spawned it.
	proc.KillGroup(proc.Detach(cmd))
	cmd.Env = append(cmd.Env, h.Env...)
	cmd.Env = append(cmd.Env, noMCPToken)
	if h.Live != nil {
		cmd.Env = append(cmd.Env, h.Live()...)
	}
	return finishNoting(ctx, w, cmd)
}

// HostShell is a persistent-shell exec backend: ONE long-lived shell process
// that every command is fed through, so shell state — a variable you `export`,
// an alias, a sourced file — survives from one command to the next, the way it
// does in a human's terminal.
//
// Why a persistent shell rather than "re-inject the remembered vars into each
// command": the agent can create state we cannot predict — `export X=…`,
// `source .env`, an alias. A persistent shell keeps all of it in its own
// memory without us having to parse every command the model writes.
//
// The one thing we DO control is the working directory. The model is told each
// call starts in the project root, so before every command we `cd` back to
// Dir. A `cd` the model runs is honored for the rest of THAT command only; the
// next command starts clean. That is the reset the user asked for — no `cd`
// bookkeeping in the model's head — while exports carry forward.
//
// Protocol: we write the command as a script, then a unique sentinel line. The
// last line of the script is `echo SENTINEL $?`, so the shell prints the
// sentinel followed by the command's exit code. A pump goroutine captures
// stdout+stderr into a line buffer; readUntil reads until it sees the sentinel
// and splits the command's output from the marker.
//
// One command at a time: the shell is one process with one stdin, so calls
// serialize on mu. A command that outlives its caller's patience does NOT hold
// that lock forever — its shell is DONATED to it (see RunPromotable) and the
// next call gets a fresh one. That is what makes a long command a background
// job rather than a stalled session.
type HostShell struct {
	Dir string
	Env []string // added to the shell's environment (DUN_HARNESS)
	// Live is exported into the shell before every command (see Env on
	// HostExec): the shell lives across /model and /effort, so a start-time
	// value would go stale.
	Live func() []string

	mu  sync.Mutex
	p   *shellProc
	seq int

	// stdinPath, when set, is the FIFO the next command's stdin reads from
	// (SetStdinPath). Reset to "" after the command starts, so a command
	// that does not ask for input gets /dev/null.
	stdinPath string
}

// SetStdinPath implements StdinExec. It points the next command's stdin at
// the FIFO at path ("" restores /dev/null). The FIFO must already exist;
// the backend opens it for writing so the command's read does not block
// waiting for a writer, and stores the write end on the job so jobs(job:N,
// input:"…") can feed it later.
func (h *HostShell) SetStdinPath(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stdinPath = path
}

// shellProc is ONE live `sh` process: the pipes we talk to it through, the
// buffer its output lands in, and how we learn it died. They are a struct
// rather than fields on HostShell because donation moves all of them at once.
type shellProc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	buf    *shLineBuf
	dead   chan struct{}    // closed when the process exits
	pumped chan struct{}    // closed when its output pipe reaches EOF
	state  *os.ProcessState // written BEFORE dead closes; read only after
}

const shSentinelPrefix = "DUN_EXEC_END_"

// pumpDrainGrace bounds how long a dying shell's output is waited for. EOF
// normally arrives the instant the process goes, but a grandchild holding the
// pipe open can delay it indefinitely, and a lost tail is a better outcome than
// a hang.
const pumpDrainGrace = 500 * time.Millisecond

// PromotableExec is an ExecBackend that can hand a running command the shell it
// occupies and step out of its way. Only the persistent shell needs this: a
// stateless backend gives every command its own process already, so there is
// nothing to donate and nothing queued behind it.
type PromotableExec interface {
	RunPromotable(ctx context.Context, command string, w io.Writer, promote <-chan struct{}) ExecResult
}

// Run feeds one command through the persistent shell, starting in Dir, and
// returns its combined output plus exit code.
func (h *HostShell) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	return h.RunPromotable(ctx, command, w, nil)
}

// RunPromotable is Run with an escape hatch. When promote closes, the shell
// this command occupies is given away to it: HostShell drops its reference, the
// lock is released, and the next call starts a fresh shell. The command is not
// killed and not restarted — it keeps running in the shell it already has, its
// output keeps arriving, and that shell dies with it.
//
// A nil promote channel never fires, which is exactly plain Run.
func (h *HostShell) RunPromotable(ctx context.Context, command string, w io.Writer, promote <-chan struct{}) ExecResult {
	h.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			h.mu.Unlock()
		}
	}
	defer unlock()

	if h.p == nil || h.p.exited() {
		if err := h.start(); err != nil {
			return ExecResult{Code: -1, Err: "persistent shell: " + err.Error()}
		}
	}
	// The shell leads its group (setsid) and the command runs in it.
	if h.p.cmd != nil && h.p.cmd.Process != nil {
		notePGID(ctx, h.p.cmd.Process.Pid)
	}

	h.seq++
	sentinel := fmt.Sprintf("%s%d", shSentinelPrefix, h.seq)
	// cd back to the project root (the reset), run the command, then mark the
	// end with the exit code. $? is the command's status because it is the
	// immediately preceding command.
	//
	// The command's stdin is /dev/null. The shell reads its commands from this
	// pipe, sentinel included, so a command that inherited it (head, read, an
	// installer's prompt) ate the sentinel and waited forever for more. Braces,
	// not a subshell: export and cd still reach the next call.
	//
	// With exec(stdin:true), stdinPath is the FIFO the harness created; the
	// command reads from it instead of /dev/null, so jobs(job:N, input:"…")
	// can feed it. stdinPath is consumed here and reset to "" so the next
	// command gets /dev/null again.
	stdinRedirect := "</dev/null"
	if h.stdinPath != "" {
		stdinRedirect = "</" + shellQuote(h.stdinPath)
		h.stdinPath = ""
	}
	script := "cd " + shellQuote(h.Dir) + " 2>/dev/null\n" +
		exportLive(h.Live) +
		"{ " + command + "\n} " + stdinRedirect + "\n" +
		"echo " + sentinel + " $?\n\n"
	if _, err := h.p.stdin.Write([]byte(script)); err != nil {
		// The shell died between calls. Start a fresh one and retry once.
		h.teardown()
		if err := h.start(); err != nil {
			return ExecResult{Code: -1, Err: "persistent shell: " + err.Error()}
		}
		if _, err := h.p.stdin.Write([]byte(script)); err != nil {
			return ExecResult{Code: -1, Err: "persistent shell: " + err.Error()}
		}
	}

	p := h.p
	res, donated := p.readUntil(ctx, w, sentinel, promote, func() {
		h.p = nil
		unlock()
	})
	if donated {
		// The donated shell existed only for this command; nothing else can
		// reach it, so it goes when the command does.
		p.kill()
		return res
	}
	if ctx.Err() != nil {
		// Cancelled: termGroup is ending this shell even if the command beat
		// it to the sentinel, so the next call must not write into it. (A
		// second termGroup on a group already gone is a no-op.)
		h.p = nil
		if !p.exited() && p.cmd != nil && p.cmd.Process != nil {
			go proc.TermGroup(p.cmd.Process.Pid, proc.KillTermGrace)
		}
		return res
	}
	if p.exited() {
		h.teardown()
	}
	return res
}

// readUntil pulls output until the sentinel line appears, returning everything
// before it plus the exit code the sentinel carries.
//
// It also watches the three things the sentinel will never arrive after:
// cancellation, promotion, and the shell dying underneath the command. That
// last one is not an error — `exit 7` and `kill $$` are commands, and the
// shell's own exit status IS the command's result. Missing it is what used to
// spin this loop forever.
//
// The bool reports whether the shell was donated; the caller owns it after.
func (p *shellProc) readUntil(ctx context.Context, w io.Writer, sentinel string, promote <-chan struct{}, onPromote func()) (ExecResult, bool) {
	var buf bytes.Buffer
	sink := io.Writer(&buf)
	if w != nil {
		sink = io.MultiWriter(&buf, w)
	}
	donated := false
	// Cancellation ENDS the command: the shell's whole process group gets
	// SIGTERM, then SIGKILL (termGroup), and the loop keeps reading until the
	// shell is dead, so the output up to the kill is kept. It used to return
	// at once and leave the command running in a shell the next call reused.
	// The shell can die on SIGTERM while a child that ignores it lives on, so a
	// cancelled read also waits for termGroup (the group empty, or SIGKILLed).
	ctxDone, canceled := ctx.Done(), false
	termDone := make(chan struct{})
	for {
		if line, ok := p.buf.popLine(); ok {
			if code, hit := splitSentinel(sink, line, sentinel); hit {
				return ExecResult{Output: buf.String(), Code: code}, donated
			}
			continue
		}
		select {
		case <-ctxDone:
			ctxDone, canceled = nil, true
			if p.cmd == nil || p.cmd.Process == nil {
				return ExecResult{Output: buf.String(), Code: -1, Err: "canceled"}, donated
			}
			go func() {
				proc.TermGroup(p.cmd.Process.Pid, proc.KillTermGrace)
				close(termDone)
			}()

		case <-promote:
			// A closed channel is always ready, so drop it after one firing.
			promote, donated = nil, true
			if onPromote != nil {
				onPromote()
			}

		case <-p.dead:
			// Let the pump reach EOF first, or the tail of the output is lost.
			select {
			case <-p.pumped:
			case <-time.After(pumpDrainGrace):
			}
			for {
				line, ok := p.buf.popLine()
				if !ok {
					break
				}
				if code, hit := splitSentinel(sink, line, sentinel); hit {
					return ExecResult{Output: buf.String(), Code: code}, donated
				}
			}
			code := -1
			if p.state != nil {
				code = p.state.ExitCode()
			}
			res := ExecResult{Output: buf.String(), Code: code}
			if canceled {
				res.Code, res.Err = -1, "canceled"
				<-termDone
			}
			return res, donated

		case <-time.After(20 * time.Millisecond):
		}
	}
}

// splitSentinel writes line to sink unless it carries the sentinel, in which
// case it writes only the part before the marker and reports the exit code.
func splitSentinel(sink io.Writer, line, sentinel string) (int, bool) {
	i := strings.Index(line, sentinel)
	if i < 0 {
		fmt.Fprintln(sink, line)
		return 0, false
	}
	if pre := line[:i]; pre != "" {
		fmt.Fprintln(sink, pre)
	}
	code := 0
	if rest := strings.TrimSpace(line[i+len(sentinel):]); rest != "" {
		if c, err := strconv.Atoi(rest); err == nil {
			code = c
		}
	}
	return code, true
}

// start spawns the persistent shell: a plain `sh` reading commands from stdin.
// Plain `sh` (no -c, no -i, no -l) gives the same reproducible, profile-free
// environment contract as HostExec's `sh -c`, but stays alive across calls.
//
// The shell must OUTLIVE any single call's context, so it is NOT created with
// CommandContext and carries no killGroup Cancel. It is detached so it can
// never race the TUI for the terminal, and killed explicitly.
//
// stdout and stderr are the SAME pipe write end, so the kernel interleaves them
// in the order they were actually written — one pipe, one pump, no cross-stream
// reordering. The pipe is ours rather than StdoutPipe's on purpose: Wait closes
// the pipes IT created, and doing that under a still-reading pump is precisely
// how a command's last lines go missing.
//
// Caller must hold h.mu.
func (h *HostShell) start() error {
	h.teardown()
	cmd := exec.Command("sh")
	cmd.Dir = h.Dir
	proc.Detach(cmd)
	cmd.Env = append(cmd.Env, h.Env...)
	cmd.Env = append(cmd.Env, noMCPToken)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pr.Close()
		_ = pw.Close()
		return err
	}
	// Drop the parent's copy of the write end, or the pump never sees EOF.
	_ = pw.Close()

	p := &shellProc{
		cmd: cmd, stdin: stdin, buf: newShLineBuf(),
		dead: make(chan struct{}), pumped: make(chan struct{}),
	}
	go func() {
		p.buf.pump(pr)
		_ = pr.Close()
		close(p.pumped)
	}()
	// Reap the shell when it exits — `exit 7` ends it, and without a Wait it
	// would linger as a zombie whose status nobody can read.
	//
	// state is stored BEFORE dead closes, and dead closes BEFORE any lock is
	// taken. Both orderings are load-bearing: readUntil observes the close and
	// then reads state, and a waiter that took h.mu first would deadlock
	// against the RunPromotable call that holds it for the whole command.
	go func() {
		_ = cmd.Wait()
		p.state = cmd.ProcessState
		close(p.dead)
	}()
	h.p = p
	return nil
}

// exited reports whether the shell process is gone. Safe without h.mu: dead is
// only ever closed, never reassigned, once the shellProc is published.
func (p *shellProc) exited() bool {
	select {
	case <-p.dead:
		return true
	default:
		return false
	}
}

// kill takes down the shell and everything it spawned. Setsid (detach) makes
// the shell its own group leader, so -pid reaches the command it was running —
// killing only the `sh` would orphan that.
//
// Once the waiter has reaped the shell (dead closed), the pgid is free and a
// stranger's group may lead with it; signalling -pid then would SIGKILL the
// stranger. Skip the group kill when exited: callers reaching kill after the
// reap (teardown after `exit`, a donated shell after its command) need only
// the stdin close and the already-closed dead wait below.
func (p *shellProc) kill() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if !p.exited() && p.cmd != nil && p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
	// The waiter goroutine owns Wait. Wait for IT, bounded, rather than calling
	// Wait a second time.
	select {
	case <-p.dead:
	case <-time.After(proc.KillGroupDelay):
	}
}

// Close ends the shell this backend owns: at session end, and when Rehoist
// swaps the exec backend wholesale (host ↔ docker, or into a worktree).
//
// It ends the SHELL, not its process group. Holding h.mu means no command is
// in flight (RunPromotable holds it for the whole command; a promoted one has
// its own shell already), so what is left in the group is what the agent
// backgrounded on purpose (`server &`, nohup) — a server a task said to leave
// running. Killing the group took those down with dun: Terminal-Bench's
// kv-store-grpc, 2026-11-06, failed with the server dead at verify time.
// A job that writes to the shell's pipe after dun exits gets EPIPE; one that
// logs to a file keeps running.
func (h *HostShell) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.p != nil {
		h.p.release()
		h.p = nil
	}
}

// release ends an idle shell and leaves its process group alone: EOF on stdin
// makes `sh` exit by itself; one that has not, after the bound, is killed by
// its own pid, not -pid.
func (p *shellProc) release() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	select {
	case <-p.dead:
		return
	case <-time.After(proc.KillGroupDelay):
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.dead:
	case <-time.After(proc.KillGroupDelay):
	}
}

// teardown kills the current shell and forgets it. Caller must hold h.mu.
func (h *HostShell) teardown() {
	if h.p != nil {
		h.p.kill()
		h.p = nil
	}
}

// shellQuote wraps a path in single quotes, escaping embedded single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// shLineBuf is a thread-safe, line-oriented FIFO fed by two goroutines (the
// shell's stdout and stderr). It is bounded so a runaway command cannot grow
// memory without bound; Run drains it as it reads.
type shLineBuf struct {
	mu    sync.Mutex
	cond  *sync.Cond
	n     int
	lines []string
	full  bool
}

const shLineBufMax = 4096 // lines held before the pumpers block

func newShLineBuf() *shLineBuf {
	b := &shLineBuf{lines: make([]string, 0, 256)}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// pump reads lines from r and enqueues them. It blocks when the buffer is full
// (backpressure into the shell, which is fine — the shell simply waits for
// room, exactly like a full pipe would).
func (b *shLineBuf) pump(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		b.mu.Lock()
		for b.n >= shLineBufMax {
			b.full = true
			b.cond.Wait()
		}
		b.lines = append(b.lines, sc.Text())
		b.n++
		b.cond.Signal()
		b.mu.Unlock()
	}
}

// popLine returns the next line, or ("", false) if none is ready.
func (b *shLineBuf) popLine() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 {
		return "", false
	}
	line := b.lines[0]
	b.lines = b.lines[1:]
	b.n--
	if b.full {
		b.full = false
		b.cond.Signal()
	}
	return line, true
}

// DockerExec runs each command in a fresh container of Image with Dir mounted at
// /work (the cwd). The container is the sandbox: model-authored commands can't
// touch the host, only the mounted worktree.
type DockerExec struct {
	Dir string
	// Sub is the working directory below Dir (a sub-agent's dir in its
	// worktree, subisolation.go); "" is Dir itself.
	Sub   string
	Image string
	// Network, if false, runs with --network none (no egress). Default false.
	Network bool
	// ExtraMounts are additional host paths mounted read-only inside the
	// container at /<name>. These are how external dependencies (e.g. a
	// sibling module referenced by go.mod replace) become accessible inside
	// the container.
	ExtraMounts []mcpserver.MountSpec
	// TmpDir is the session's isolation tmp (isotmp.go), mounted read-only at
	// its own path so a saved result's path means the same file in here as on
	// the host. "" mounts nothing.
	TmpDir string
	// SockDir is the session socket's dir when it is not TmpDir
	// ($XDG_RUNTIME_DIR/dun/<id>), mounted read-only at its own path so
	// $DUN_CTL reaches the socket from in here. "" mounts nothing.
	SockDir string
	// Live is asked at every command; its values are passed with Env.
	Live func() []string
	// Env is passed to the container (-e): DUN_HARNESS names a file in TmpDir.
	Env []string
	// Bin is the host's dun binary (static), mounted read-only as
	// /usr/local/bin/dunctl (CtlPath) for the session's dunctl; JobsDir is
	// the session's jobs dir, mounted read-write at its own path (its .in
	// FIFOs take input). "" mounts nothing.
	Bin, JobsDir string
	// PlanDir is the session's plan dir ($DUN_PLAN's, in DUN_HOME), mounted
	// read-write at its own path, so bash in here edits the plan file.
	PlanDir string
	// SessionDir is the session's directory ($DUN_PLAN's: plansvc.SessionDir),
	// mounted read-write at its own path too.
	SessionDir string
}

// CtlPath is where a container has dunctl: on the image's PATH, and
// under that name only (run as dunctl, the binary is the model-facing CLI).
const CtlPath = "/usr/local/bin/dunctl"

// runArgs builds the `docker run` argv for one command in a container called
// name.
func (d DockerExec) runArgs(name, command string) []string {
	// --name is what makes the run addressable by `docker stop`. Killing the
	// `docker run` CLIENT does not stop what it started: the container runs to
	// completion and only then does --rm remove it. Survivable when the only
	// canceller was session teardown; with a 5m deadline on every foreground
	// exec it is a routine leak — a timed-out `go test` would keep burning the
	// machine's cores long after dun reported it killed.
	// --user matches the host UID:GID so files created in the container are
	// owned by the same user that runs the MCP servers on the host — without
	// it, exec creates root-owned files that the file tools can't overwrite.
	uid := envInt("UID", "0")
	gid := envInt("GID", "0")
	args := []string{
		"run", "--rm", "--name", name,
		"--user", uid + ":" + gid,
		"-v", d.Dir + ":/work", "-w", path.Join("/work", filepath.ToSlash(d.Sub)),
	}
	if !d.Network {
		args = append(args, "--network", "none")
	}
	if d.TmpDir != "" {
		args = append(args, "-v", d.TmpDir+":"+d.TmpDir+":ro")
	}
	if d.SockDir != "" && d.SockDir != d.TmpDir {
		args = append(args, "-v", d.SockDir+":"+d.SockDir+":ro")
	}
	if d.Bin != "" {
		args = append(args, "-v", d.Bin+":"+CtlPath+":ro")
	}
	if d.JobsDir != "" {
		args = append(args, "-v", d.JobsDir+":"+d.JobsDir)
	}
	if d.SessionDir != "" && d.SessionDir != d.PlanDir {
		args = append(args, "-v", d.SessionDir+":"+d.SessionDir)
	}
	if d.PlanDir != "" {
		args = append(args, "-v", d.PlanDir+":"+d.PlanDir)
	}
	for _, kv := range d.Env {
		args = append(args, "-e", kv)
	}
	if d.Live != nil {
		for _, kv := range d.Live() {
			args = append(args, "-e", kv)
		}
	}
	// Mount extra paths read-only at /<name>.
	for _, m := range d.ExtraMounts {
		args = append(args, "-v", m.Source+":/"+m.Name+":ro")
	}
	args = append(args, shadowDundSockets(d)...)
	return append(args, d.Image, "sh", shellFlags, command)
}

// shadowDundSockets are the tmpfs mounts that hide dund's sockets
// (dund.sock, mcp.sock: ctl.HomeSocket, $DUN_MCP_SOCK) from a container
// any of whose bind mounts contains their directory (a workspace of
// $HOME, an extra mount of ~). A container caller reaches dund only
// through its engine's ctl.sock ($DUN_CTL), as that session: dund's
// inSession check never sees it (docs/security.md). A bind that is a
// socket's directory itself is shadowed whole.
func shadowDundSockets(d DockerExec) []string {
	binds := [][2]string{{d.Dir, "/work"}}
	for _, m := range d.ExtraMounts {
		binds = append(binds, [2]string{m.Source, "/" + m.Name})
	}
	for _, p := range []string{d.TmpDir, d.SockDir, d.JobsDir, d.SessionDir, d.PlanDir} {
		binds = append(binds, [2]string{p, p})
	}
	for _, b := range slices.Clone(binds) {
		if r, err := filepath.EvalSymlinks(b[0]); b[0] != "" && err == nil && r != b[0] {
			binds = append(binds, [2]string{r, b[1]})
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, dir := range dundSocketDirs() {
		for _, b := range binds {
			rel, err := filepath.Rel(b[0], dir)
			if b[0] == "" || err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
				continue
			}
			dst := path.Join(b[1], filepath.ToSlash(rel))
			if !seen[dst] {
				seen[dst] = true
				out = append(out, "--mount", "type=tmpfs,destination="+dst)
			}
		}
	}
	return out
}

// dundSocketDirs are the directories dund's sockets are bound in, each
// as given and with its symlinks resolved.
func dundSocketDirs() []string {
	home := DunHome()
	socks := []string{ctl.HomeSocket(home, "dund"), ctl.HomeSocket(home, "mcp")}
	if p := os.Getenv("DUN_MCP_SOCK"); p != "" {
		socks = append(socks, p)
	}
	var dirs []string
	for _, s := range socks {
		dir := filepath.Dir(s)
		dirs = append(dirs, dir)
		if r, err := filepath.EvalSymlinks(dir); err == nil && r != dir {
			dirs = append(dirs, r)
		}
	}
	return dirs
}

func (d DockerExec) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	name := containerName()
	cmd := proc.KillGroup(proc.Detach(exec.CommandContext(ctx, "docker", d.runArgs(name, command)...)))
	// Stop the CONTAINER on cancel, then let killGroup take the client. Best
	// effort and deliberately unchecked: if the daemon is gone or the container
	// already exited, there is nothing to report and nothing to do about it.
	kill := cmd.Cancel
	cmd.Cancel = func() error {
		_ = proc.Detach(dockerStop(name)).Run()
		return kill()
	}
	return finish(ctx, w, cmd)
}

// containerName makes a run addressable by `docker stop`. Uniqueness only has
// to hold among live containers, so pid + a counter is enough — two dun
// processes cannot collide, and one dun cannot collide with itself.
var containerSeq atomic.Int64

func containerName() string {
	return fmt.Sprintf("dun-%d-%d", os.Getpid(), containerSeq.Add(1))
}

// dockerStopGrace is how long the container gets to exit on SIGTERM before
// docker kills it. Short on purpose: this path only runs when the command has
// ALREADY overrun its deadline, so a slow, polite shutdown is just more waiting.
const dockerStopGrace = "2"

func dockerStop(name string) *exec.Cmd {
	return exec.Command("docker", "stop", "--time", dockerStopGrace, name)
}

// finish runs cmd, capturing combined output and teeing it to w as it arrives.
//
// Stdout and Stderr are set to the SAME writer value on purpose: os/exec gives
// both streams one pipe (and one copying goroutine) when the two are interface-
// equal, which is what makes the interleaving faithful and race-free. Assigning
// two separate-but-equivalent writers would silently get two goroutines racing
// on the buffer.
func finish(ctx context.Context, w io.Writer, cmd *exec.Cmd) ExecResult {
	return runCmd(ctx, w, cmd, false)
}

// finishNoting is finish for a command that leads its own process group (a
// host command): the group is reported to the job running it (notePGID).
func finishNoting(ctx context.Context, w io.Writer, cmd *exec.Cmd) ExecResult {
	return runCmd(ctx, w, cmd, true)
}

func runCmd(ctx context.Context, w io.Writer, cmd *exec.Cmd, note bool) ExecResult {
	var buf bytes.Buffer
	sink := io.Writer(&buf)
	if w != nil {
		sink = io.MultiWriter(&buf, w)
	}
	cmd.Stdout, cmd.Stderr = sink, sink
	err := cmd.Start()
	if err == nil {
		if note {
			notePGID(ctx, cmd.Process.Pid)
		}
		err = cmd.Wait()
	}

	res := ExecResult{Output: buf.String()}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.Code = ee.ExitCode()
		} else {
			// No exit status at all: the binary was missing, the cwd was bad,
			// or Wait itself failed. -1 with the reason kept.
			res.Code, res.Err = -1, err.Error()
		}
	}
	return res
}

// execGrace is how long an exec call waits for a command before handing it to
// the background. Everything ordinary — a build, a focused test run, a git
// command — answers well inside this; anything that does not is by definition
// long enough to be worth watching asynchronously instead of blocking on.
//
// 30s because the failure it replaces was measured in TEN-MINUTE units: a
// wedged `go test` held a session silent for its full timeout, twice in one
// hour, while nothing in the loop could tell "working" from "stuck".
const execGrace = 30 * time.Second

// execGraceMax caps a model-set `timeout`. A Terminal-Bench model set 900 and
// sat 15 min in one call, unable to see anything else: past the cap the
// command is a job like any other, and the handoff (and a finish cutting a
// later wait, workEnded) covers the rest. Nothing is killed at the cap. A var
// so a test can shorten it.
var execGraceMax = 5 * time.Minute

// execGraceChat caps a model-set `timeout` in the chat with the person
// (Harness.inChat; i_1mamp6xxjcpt8bdsy8h63n, sim S19): a deploy run with
// timeout 300 kept the chat silent 2.5 minutes, the person looking at a
// busy chat with no word. Their message already ends the wait (userWaiting),
// so the cap is not about delivery: it is how long the chat may go quiet.
// A job costs the work nothing (its end is a notice that wakes the agent),
// so past twice the default grace the command is a job and the agent says
// so; a focused test run or a build still answers inline.
const execGraceChat = 2 * execGrace

// execToolDef is the tool the model calls to run commands.
//
// person says whether someone may write while a command runs: not a
// sub-agent, a --non-interactive run or an MCP worker. b is the backend the
// commands run in: its start dir is named (execWhere). The tool set is rebuilt
// when the backend changes (Rehoist), so the named dir follows a worktree.
func execToolDef(person bool, b ExecBackend) llm.ToolDef {
	var td llm.ToolDef
	td.Type = "function"
	td.Function.Name = "exec"
	waitNote := "It becomes a job at once when"
	if person {
		waitNote = "If the user writes while you wait, it becomes a job at once and their message is in the result. The same happens when"
	}
	td.Function.Description = "Run a shell command (build, test, git, …). " + execWhere(b) + " Returns stdout and stderr together; a " +
		"non-zero exit is shown as [exit: …].\n" +
		"A command still running after `timeout` (30s) is not killed: it becomes background job #N and you " +
		"are notified when it finishes: do not sleep or poll for it. " + waitNote +
		" another background job or a sub-agent finishes while you wait: its notice is in the result. Its output is its log: read " +
		"it with file_read while it runs. " +
		"Commands that need interactive input (a password prompt, `ssh-copy-id`) should set stdin:true; " +
		"feed input with jobs({job:N, input:\"…\"}). Without stdin:true the command gets /dev/null and any prompt hangs it."
	td.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{"type": "string", "description": "the shell command to run"},
			"timeout": map[string]any{"type": "integer", "description": "seconds to wait for the command before it becomes a background job (default 30, at most 300)"},
			"stdin":   map[string]any{"type": "boolean", "description": "true: open a stdin pipe for the command (for interactive prompts). Default false (/dev/null). Feed input later with jobs({job:N, input:\"…\"})"},
		},
		"required": []string{"command"},
	}
	return td
}

// execWhere is the description's sentence on where a command starts and what
// carries over. Only the persistent shell keeps an `export`: HostExec and
// DockerExec start a fresh process (a fresh container) per call.
func execWhere(b ExecBackend) string {
	dir := execStartDir(b)
	if dir == "" {
		dir = "the project root"
	}
	// The rule against a leading `cd <dir>` is the system prompt's
	// (systemExecDir), said once.
	s := "Each call starts in " + dir + ". A `cd` does not carry over to the next call; for a subdirectory, use `cd sub && …`."
	if _, ok := b.(DockerExec); ok {
		return s
	}
	if _, ok := b.(HostExec); ok {
		return s
	}
	return s + " A variable you `export` persists into the next call."
}

// withExec wraps a dispatcher so the built-in "exec" tool is handled locally.
//
// There is no foreground path any more. Every command starts as a job (see
// Harness.startJob) and the only question this asks is who reports it: if it
// finishes within its grace, the output comes back as an ordinary tool result
// and the job never surfaces; if it does not, the job is promoted — it takes
// over the shell, gets a number, and the model is told where to look.
//
// That is the whole point. A command can no longer hold the session: the worst
// case is a job the model was told about, not a turn that never ends.
//
// The grace also ends when the user writes (userWaiting, from Harness.Say):
// the job is promoted early and the message rides the handoff, so a model
// that asked to wait an hour reads it now — and can look at the job's output
// so far instead of waiting for the end.
//
// It ends the same way when other background work ends (workEnded: a job's
// completion or a sub-agent's report): the notice rides the handoff, so a
// model that waits in exec beside a job hears of its finish at once.
//
// graceMax caps a model-set timeout; 0 is execGraceMax (Harness.execGraceMax).
func withExec(inner agent.ToolDispatcher, backend ExecBackend, onCall func(string, map[string]any, string), startJob func(command, stdinPath string) *bgJob, spill func(command, output string) string, userWaiting, workEnded func() <-chan struct{}, graceMax time.Duration) agent.ToolDispatcher {
	graceMax = orDefault(graceMax, execGraceMax)
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != "exec" {
			return inner(ctx, tc)
		}
		args, perr := parseExecArgs(tc.Function.Arguments)
		if perr != nil {
			return llm.TextResult("ERROR: " + perr.Error()), nil
		}
		if strings.TrimSpace(args.Command) == "" {
			return llm.TextResult("ERROR: exec requires a non-empty command"), nil
		}
		if _, _, reason, ok := selfKillGuard(args.Command); !ok {
			// The self-kill guard (selfkillguard.go): a kill-by-pattern that
			// matches dun's own process tree is refused before it runs.
			return llm.TextResult(reason), nil
		}

		// NOT capped here: the cap is applied once, around every tool, in
		// withRecapWatch. Capping twice would spill the same output twice.
		if startJob == nil {
			// No job machinery (a bare dispatcher in a test): run it straight.
			res := backend.Run(ctx, args.Command, nil)
			if res.Failed() {
				markExecFailed(ctx) // a failure (execoutcome.go)
			}
			markExecVerdict(ctx, execVerdict(res, true, 0))
			markExecLedger(ctx, res, true, 0)
			out := renderForeground(res)
			if onCall != nil {
				onCall("exec", map[string]any{"command": args.Command}, out)
			}
			return llm.TextResult(out), nil
		}

		grace := execGrace
		if args.Timeout != nil {
			grace = time.Duration(*args.Timeout) * time.Second
		}
		if grace < 0 {
			grace = 0
		}
		capped := grace > graceMax
		if capped {
			grace = graceMax
		}

		var user <-chan struct{} // nil blocks forever: no harness, no wake
		if userWaiting != nil {
			user = userWaiting()
		}
		var ended <-chan struct{} // nil blocks forever, as user does
		if workEnded != nil {
			ended = workEnded()
		}
		start := time.Now()

		// stdin:true opens a FIFO the command reads from, so jobs({job:N,
		// input:"…"}) can feed it. Only the persistent shell (StdinExec)
		// supports this; a stateless backend gives every command /dev/null.
		stdinPath := ""
		if args.Stdin {
			if se, ok := backend.(StdinExec); ok {
				if p, err := mkStdinFIFO(); err == nil {
					stdinPath = p
					se.SetStdinPath(p)
				}
			}
		}
		j := startJob(args.Command, stdinPath)
		hbNote := ""
		if args.Heartbeat != "" {
			n, err := j.setHeartbeat(args.Heartbeat)
			if err != nil {
				n = err.Error() + "; the session's interval applies."
			}
			hbNote = "\n[jobs] " + n
		}
		// End call (toolend.go): the command and everything it started are
		// killed, and the call waits for it to go, bounded as a kill is.
		onCallEnd(ctx, func() { j.kill("the user (End call)") })
		woken, cut := false, false
		if grace > 0 {
			t := time.NewTimer(grace)
			select {
			case <-j.doneCh:
			case <-t.C:
			case <-ctx.Done():
			case <-user:
				woken = true
			case <-ended:
				cut = true
			}
			t.Stop()
		}
		if _, ok := EndedReason(ctx); ok {
			select {
			case <-j.doneCh:
			case <-time.After(jobKillWait):
			}
		}
		if woken || cut {
			// The wake may be the command's own doing (its plan edit closed
			// the last step: the conductor's notice): a short wait keeps a
			// command that is ending from becoming a job.
			t := time.NewTimer(j.h.handoverWait()) // a bound, not a poll: the command's end ends it
			select {
			case <-j.doneCh:
			case <-t.C:
			case <-ctx.Done():
			}
			t.Stop()
		}
		// jobs.max (agentlimits.go): at the limit the command stays here.
		held, running, limit := j.holdForJobSlot(ctx)
		res, done := j.settle()
		if res.Failed() || !done {
			markExecFailed(ctx) // failed, or ran past its timeout (execoutcome.go)
		}
		markExecVerdict(ctx, execVerdict(res, done, j.id))
		markExecLedger(ctx, res, done, j.id)
		out := renderForeground(res)
		if !done {
			// The time it actually waited: a wake or an interrupt ends the
			// grace early, and "after 10m" for a 12 s wait misleads.
			out = j.handoffNotice(min(grace, time.Since(start)))
			if woken {
				out += "\nHanded over early because a message arrived (the user wrote, or another dun session did) — it follows."
			}
			if cut {
				out += "\nHanded over early because other background work finished — its notice follows."
			}
			if capped && args.Timeout != nil {
				out += fmt.Sprintf("\nYour timeout of %ds was capped at %ds.", *args.Timeout, int(graceMax.Seconds()))
			}
			out += hbNote // said only when it became a job: a heartbeat is a job's
		}
		if held > 0 {
			out += "\n" + jobHeldNote(held, running, limit, done)
		}
		if onCall != nil {
			onCall("exec", map[string]any{"command": args.Command}, out)
		}
		return llm.TextResult(out), nil
	}
}

// mkStdinFIFO creates a named FIFO in the system temp dir for a command's
// stdin. The harness opens it O_RDWR (startJobStdin) so the open does not
// block waiting for a reader; the shell's < redirect is the reader.
//
// Go has no os.Mkfifo; syscall.Mknod with S_IFIFO is the portable Unix call.
// This is not available on Windows, but dun's exec backends are Unix-only.
func mkStdinFIFO() (string, error) {
	dir, err := ctl.TmpDir("stdin")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err := syscall.Mknod(p, syscall.S_IFIFO|0o600, 0); err != nil {
		return "", err
	}
	return p, nil
}

// exportLive is the export line that goes before a command in the persistent
// shell: its own line, so a command's text and its exit status ($? is read
// after the command's braces) are untouched, and it prints nothing.
func exportLive(live func() []string) string {
	if live == nil {
		return ""
	}
	var b strings.Builder
	for _, kv := range live() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		b.WriteString("export " + k + "=" + shellQuote(v) + "\n")
	}
	return b.String()
}

type execArgs struct {
	Command string
	Timeout *int
	Stdin   bool
	// Heartbeat is the job's reminder interval if it becomes one (dun's
	// bash; childmon.go), "" the session's.
	Heartbeat string
}

// parseExecArgs reads exec's arguments, tolerating what models send:
// cmd or script for command, a timeout as a number or numeric string, a
// stdin of "true". Arguments that are not a JSON object, or a field of
// the wrong kind, are an error that names the shape.
func parseExecArgs(raw string) (execArgs, error) {
	const shape = `expected a JSON object {"command": string, "timeout": seconds (number), "stdin": boolean}`
	var a execArgs
	if strings.TrimSpace(raw) == "" {
		return a, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return a, fmt.Errorf("exec arguments are not valid: %v; %s", err, shape)
	}
	for _, k := range []string{"command", "cmd", "script"} {
		v, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return a, fmt.Errorf("exec %s must be a string; %s", k, shape)
		}
		a.Command = s
		break
	}
	if v, ok := m["timeout"]; ok && string(v) != "null" {
		var f float64
		if err := json.Unmarshal(v, &f); err != nil {
			var s string
			if json.Unmarshal(v, &s) != nil {
				return a, fmt.Errorf("exec timeout must be a number of seconds; %s", shape)
			}
			f, err = strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil {
				return a, fmt.Errorf("exec timeout %q is not a number of seconds; %s", s, shape)
			}
		}
		t := int(f)
		a.Timeout = &t
	}
	if v, ok := m["stdin"]; ok {
		var b bool
		if json.Unmarshal(v, &b) != nil {
			var s string
			if json.Unmarshal(v, &s) != nil || (s != "true" && s != "false") {
				return a, fmt.Errorf("exec stdin must be true or false; %s", shape)
			}
			b = s == "true"
		}
		a.Stdin = b
	}
	if v, ok := m["heartbeat"]; ok && string(v) != "null" {
		var hs string
		if json.Unmarshal(v, &hs) != nil {
			var n float64
			if json.Unmarshal(v, &n) != nil {
				return a, fmt.Errorf("exec heartbeat must be a duration such as \"10m\"; %s", shape)
			}
			hs = strconv.Itoa(int(n)) // whole minutes
		}
		a.Heartbeat = hs
	}
	return a, nil
}
