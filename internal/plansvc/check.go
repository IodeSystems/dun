package plansvc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// The done-when check (docs/sessions.md "Plan file"): a step's done when
// names its check as a backticked command; close runs it and refuses a
// failing one, so the step stays open. The command runs on the host's
// Runner, in the host's sandbox: dun's engine gives its session's exec
// backend (never its persistent shell), a gateway its own.

// DefaultCheckTimeout bounds a done-when check when the host says nothing
// (dun's is ctl.DefaultCheckTimeout, the same five minutes).
const DefaultCheckTimeout = 5 * time.Minute

// Runner runs one check command to its end, or until ctx ends: its process
// group is then killed before Run returns.
type Runner interface {
	Run(ctx context.Context, command string) ExecResult
}

// RunnerFunc is a func as a Runner.
type RunnerFunc func(ctx context.Context, command string) ExecResult

// Run calls f.
func (f RunnerFunc) Run(ctx context.Context, command string) ExecResult { return f(ctx, command) }

// ExecResult is what a check command came to.
type ExecResult struct {
	// Output is combined stdout and stderr.
	Output string
	// Code is the exit status; -1: it never ran, or a signal ended it.
	Code int
	// Err is a spawn failure that has no exit status of its own.
	Err string
	// Failed: it did not pass (a non-zero code, an Err, or killed).
	Failed bool
	// Streams: Stdout and Stderr are set, each apart (ShellRunner); a
	// living artifact keeps stdout only. Else only Output is.
	Streams        bool
	Stdout, Stderr string
}

// CheckResult is the result of done when's command.
type CheckResult struct {
	Command string // "": done when names no command
	Exit    *int
	Output  string
	Problem string // "": it passed
	// TimedOut: the deadline ended it (the step stays open).
	TimedOut bool
}

// checkOutputMax is how much of a check's output is kept: its tail.
const checkOutputMax = 1200

// RunCheck runs the command in node n's done when (if it has one) on r. ctx
// ends it (its process group is killed); timeout bounds it.
func RunCheck(ctx context.Context, r Runner, n *taskgraph.Node, timeout time.Duration) CheckResult {
	cmd := planfile.CheckCommand(n.DoneWhen)
	if cmd == "" {
		return CheckResult{}
	}
	c := CheckResult{Command: cmd}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	res := r.Run(ctx, cmd)
	cause := ctx.Err()
	cancel()
	code := res.Code
	c.Exit = &code
	out := strings.TrimSpace(res.Output)
	if len(out) > checkOutputMax {
		out = "… " + cutFront(out[len(out)-checkOutputMax:])
	}
	c.Output = out
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		c.Problem = fmt.Sprintf("done when's check `%s` timed out after %s (limit %s) and was killed", cmd, time.Since(start).Round(time.Second), timeout)
		c.TimedOut = true
	case errors.Is(cause, context.Canceled):
		c.Problem = fmt.Sprintf("done when's check `%s` was cancelled after %s and killed", cmd, time.Since(start).Round(time.Second))
	case res.Failed:
		why := fmt.Sprintf("exited %d", code)
		if res.Err != "" {
			why = res.Err
		}
		c.Problem = fmt.Sprintf("done when's check `%s` %s", cmd, why)
	}
	return c
}

// cutFront drops the bytes of a rune cut at s's start.
func cutFront(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r != utf8.RuneError || size != 1 {
			break
		}
		s = s[1:]
	}
	return s
}

// ParseTimeout is a check timeout as a person writes it: a Go duration
// ("90s", "5m") or seconds ("90"); "" is def.
func ParseTimeout(s string, def time.Duration) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d, nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && n > 0 {
		return time.Duration(n * float64(time.Second)), nil
	}
	return 0, fmt.Errorf("not a duration: %q (e.g. 90s, 5m, 1h)", s)
}

// Flights runs each step's check once at a time: closers of the same step
// attach to the check in flight (one check runs, not one per retry), and it
// is killed when the last of them goes. The zero value is ready.
type Flights struct {
	mu sync.Mutex
	m  map[string]*flight
}

// flight is one step's done-when check in flight.
type flight struct {
	cmd    string
	start  time.Time
	cancel context.CancelFunc
	done   chan struct{}
	res    CheckResult
	refs   int // guarded by Flights.mu
}

// Run runs n's check on r for a close under ctx (the request's: its end
// kills the check's process group), single-flight per key (the step, or a
// plan and step for a host with several plans). A second close while the
// check runs waits on it and gets its result. The check stops when every
// waiter has gone. attached: the check was another close's.
func (f *Flights) Run(ctx context.Context, key string, r Runner, n *taskgraph.Node, timeout time.Duration) (CheckResult, bool) {
	attached := true
	f.mu.Lock()
	fl := f.m[key]
	if fl == nil {
		cmd := planfile.CheckCommand(n.DoneWhen)
		if cmd == "" {
			f.mu.Unlock()
			return CheckResult{}, false
		}
		attached = false
		fctx, cancel := context.WithCancel(context.Background())
		fl = &flight{cmd: cmd, start: time.Now(), cancel: cancel, done: make(chan struct{})}
		if f.m == nil {
			f.m = map[string]*flight{}
		}
		f.m[key] = fl
		node := *n
		go func() {
			res := RunCheck(fctx, r, &node, timeout)
			f.mu.Lock()
			fl.res = res
			delete(f.m, key)
			f.mu.Unlock()
			cancel()
			close(fl.done)
		}()
	}
	fl.refs++
	f.mu.Unlock()
	select {
	case <-fl.done:
		return fl.res, attached
	case <-ctx.Done():
		f.mu.Lock()
		fl.refs--
		last := fl.refs == 0
		f.mu.Unlock()
		if last {
			fl.cancel()
			<-fl.done // the process group is gone before the handler returns
		}
		return CheckResult{Command: fl.cmd, Problem: "the client went away: check cancelled"}, attached
	}
}

// Running is when key's check in flight started; ok false with none.
func (f *Flights) Running(key string) (start time.Time, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fl := f.m[key]; fl != nil {
		return fl.start, true
	}
	return time.Time{}, false
}

// Waiters is how many closes wait on checks in flight, all keys together
// (a test sees a second close attach before it lets the check end).
func (f *Flights) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, fl := range f.m {
		n += fl.refs
	}
	return n
}

// Len is how many checks are in flight.
func (f *Flights) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.m)
}

// CheckNote is the line a close says before it runs n's check (dunctl
// prints it on stderr): a close ran its check for minutes with no word
// that it ran anything, and the agent ran the same command beside it. ""
// when done when names no command.
func CheckNote(f *Flights, key string, n *taskgraph.Node, timeout time.Duration) string {
	cmd := planfile.CheckCommand(n.DoneWhen)
	if cmd == "" {
		return ""
	}
	if start, ok := f.Running(key); ok {
		return fmt.Sprintf("waiting on step %s's done-when check, running %s: `%s` (do not run it yourself too)",
			n.ID, time.Since(start).Round(time.Second), cmd)
	}
	return fmt.Sprintf("running step %s's done-when: `%s` (up to %s; do not run it yourself too)", n.ID, cmd, timeout)
}

// Checked is what a host records of a close's check that ran: the
// result, whether it passed, and its problems.
type Checked func(id string, c CheckResult, ok bool, problems []string)

// CloseCheck is the check of a step closed by its owner (plan close): done
// when's command runs on r, the result goes to record, and a failing check
// refuses the close, so the step stays open; the refusal names why and the
// next move. A step with no command is let through (ran false). key is the
// flight's key (Flights.Run).
func CloseCheck(ctx context.Context, f *Flights, key string, r Runner, n *taskgraph.Node, timeout time.Duration, record Checked) (ran bool, err error) {
	id := n.ID
	c, attached := f.Run(ctx, key, r, n, timeout)
	if c.Command == "" {
		return false, nil
	}
	if c.Problem != "" && ctx.Err() != nil {
		return true, errors.New(c.Problem) // the client left: nobody reads it, nothing recorded
	}
	ok := c.Problem == ""
	if attached && ok {
		return true, nil // the check's starter records it
	}
	var problems []string
	if !ok {
		problems = []string{c.Problem}
	}
	if record != nil {
		record(id, c, ok, problems)
	}
	if ok {
		return true, nil
	}
	msg := fmt.Sprintf("step %s stays open: %s", id, c.Problem)
	if c.Output != "" {
		msg += "\n" + OneLineTail(c.Output, 400)
	}
	if c.TimedOut {
		return true, errors.New(msg + "\nMake done when's command faster or narrower (a single package, -run), then close the step again.")
	}
	return true, errors.New(msg + fmt.Sprintf("\nFix it and close it again, or block step %s ([!] with reason:) if the check cannot pass.", id))
}

// OneLineTail is s's last max bytes on one line.
func OneLineTail(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return "… " + cutFront(s[len(s)-max:])
}
