package dund

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	dunproc "github.com/iodesystems/dun/internal/proc"
	"github.com/iodesystems/dun/proto"
)

// Loop gates (docs/scheduling.md "Gates", Carl 2026-12-09): a loop may carry
// a bash command that dund runs when the loop falls due, before anything
// else. Exit 0 fires the loop with the command's output in the message;
// anything else skips the run, with no engine started and no model call, and
// the loop moves on by its pace. The person sets it (/loop, /schedule edit)
// or the model on its own loop (loop_ctl, dunctl loop gate), and the entry
// keeps who set it (SchedEntry.GateBy): a gate the person set stands
// against the model's loop_ctl (errGateModel), and a save from before
// provenance reads as the person's.

var (
	// gateTimeoutMax bounds one gate run; a fixed loop's is also under half
	// its interval, so a slow gate cannot eat the next run.
	gateTimeoutMax = 5 * time.Minute
	// gateOutMax is what a gate's output is kept to in memory; past it, the
	// rest is dropped (the spilled file says so).
	gateOutMax = 8 << 20
)

// gateKeep is how many spilled gate outputs a loop keeps; older go.
const gateKeep = 5

// errGateModel refuses a gate in loop_ctl, the model's.
var errGateModel = harness.ErrLoopGate

// gateResult is one gate run, and on a pass the block the firing carries.
type gateResult struct {
	run   proto.GateRun
	block string
}

// gateTimeout is e's gate's time limit.
func gateTimeout(e schedEntry) time.Duration {
	if e.Every > 0 {
		return min(gateTimeoutMax, e.Every/2)
	}
	return gateTimeoutMax
}

// runGate runs e's gate (off the scheduler goroutine) and files the result.
func (sc *scheduler) runGate(e schedEntry) {
	r := sc.gate(e, gateTimeout(e))
	if r.run.At.IsZero() {
		r.run.At = sc.now()
	}
	sc.gateDone(e, r)
}

// gateDone files a gate result for e as it was when the gate started: a
// pass is fired at the next look; a fail moves the loop on by its pace.
// An entry cancelled, pushed or re-gated meanwhile ignores the result.
func (sc *scheduler) gateDone(started schedEntry, r gateResult) {
	now := sc.now()
	sc.mu.Lock()
	delete(sc.gating, started.ID)
	e, ok := sc.entries[started.ID]
	if !ok || !e.At.Equal(started.At) || e.Gate != started.Gate {
		sc.mu.Unlock()
		sc.poke()
		return
	}
	run := r.run
	e.GateLast = &run
	if run.Passed() {
		sc.passed[e.ID] = r
	} else {
		e.Gated++
		e.At = now.Add(gateRetry(e))
	}
	sc.mu.Unlock()
	sc.changed()
}

// gateRetry is when a loop whose gate failed tries again: its interval, or
// a self-paced loop's last loop_ctl pace, else selfPaceDefault.
func gateRetry(e *schedEntry) time.Duration {
	switch {
	case e.Every > 0:
		return e.Every
	case e.Pace > 0:
		return e.Pace
	}
	return selfPaceDefault
}

// runGate runs e's gate as the person, with bash -c, in its session's
// workspace, stdin /dev/null, stdout and stderr together; on a pass it
// renders the block the firing carries, spilling a large output to the
// session's jobs dir.
func (s *Service) runGate(e schedEntry, timeout time.Duration) gateResult {
	ses, err := s.Get(e.Owner, e.Session)
	if err != nil {
		return gateResult{run: proto.GateRun{At: time.Now(), Exit: -1, First: err.Error()}}
	}
	dir, sessionFile := ses.workspace, harness.SessionFile(ses.workspace, ses.id)
	out, run := execGate(e.Gate, dir, timeout)
	run.At = time.Now()
	r := gateResult{run: run}
	if run.Passed() {
		r.block = gateBlock(e, out, sessionFile)
	}
	return r
}

// execGate runs cmd in dir for at most timeout.
func execGate(cmd, dir string, timeout time.Duration) (string, proto.GateRun) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := dunproc.KillGroup(dunproc.Detach(exec.CommandContext(ctx, "bash", "-c", cmd)))
	c.Dir = dir
	var buf capBuf
	buf.max = gateOutMax
	c.Stdout, c.Stderr = &buf, &buf // one writer: in order, as exec does
	err := c.Run()
	out := buf.String()
	run := proto.GateRun{First: firstLine(out)}
	var ee *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		run.Exit, run.TimedOut = -1, true
		run.First = "timed out after " + timeout.String()
	case errors.As(err, &ee):
		run.Exit = ee.ExitCode()
	case err != nil:
		run.Exit, run.First = -1, err.Error()
	}
	return out, run
}

// gateBlock is the gate's output as the firing carries it: whole when it
// fits execInlineMax, else clipped as exec clips, the whole saved as
// gate-<loop>-<run>.out in the session's jobs dir, which the model reads
// with no grant.
func gateBlock(e schedEntry, out, sessionFile string) string {
	run := e.Iteration + 1
	spill := func(command, output string) string {
		if sessionFile == "" {
			return ""
		}
		dir := harness.JobsDir(sessionFile)
		if os.MkdirAll(dir, 0o700) != nil {
			return ""
		}
		p := filepath.Join(dir, fmt.Sprintf("gate-%d-%d.out", e.ID, run))
		if err := os.WriteFile(p, fmt.Appendf(nil, "$ %s\n\n%s", command, output), 0o600); err != nil {
			log.Printf("dund: loop %d gate: %v", e.ID, err)
			return ""
		}
		pruneGates(dir, e.ID)
		return p
	}
	body := strings.TrimRight(harness.CapExecOutput(out, e.Gate, spill), "\n")
	if strings.TrimSpace(body) == "" {
		body = "(no output)"
	}
	content := "$ " + e.Gate + "\n" + body
	fence := strings.Repeat("`", max(3, longestRun(content, '`')+1))
	return "Gate output (exit 0):\n" + fence + "\n" + content + "\n" + fence
}

// pruneGates keeps loop id's newest gateKeep spilled outputs in dir.
func pruneGates(dir string, id int) {
	prefix := fmt.Sprintf("gate-%d-", id)
	ents, _ := os.ReadDir(dir)
	var runs []int
	for _, de := range ents {
		n, ok := strings.CutPrefix(de.Name(), prefix)
		if !ok {
			continue
		}
		if r, err := strconv.Atoi(strings.TrimSuffix(n, ".out")); err == nil && strings.HasSuffix(n, ".out") {
			runs = append(runs, r)
		}
	}
	sort.Ints(runs)
	for len(runs) > gateKeep {
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("%s%d.out", prefix, runs[0])))
		runs = runs[1:]
	}
}

func longestRun(s string, c byte) int {
	best, n := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clipLine(s, 120)
}

// capBuf is a buffer that keeps its first max bytes and counts the rest.
type capBuf struct {
	b       bytes.Buffer
	max     int
	dropped int
}

func (c *capBuf) Write(p []byte) (int, error) {
	n := len(p)
	if room := max(c.max-c.b.Len(), 0); room < n {
		c.dropped += n - room
		p = p[:room]
	}
	c.b.Write(p)
	return n, nil
}

func (c *capBuf) String() string {
	if c.dropped > 0 {
		return c.b.String() + fmt.Sprintf("\n[gate output past %d bytes dropped: %d bytes]\n", c.max, c.dropped)
	}
	return c.b.String()
}
