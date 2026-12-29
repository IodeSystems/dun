package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/procstat"
	"github.com/iodesystems/dun/internal/textfmt"
)

// dun's listing and job verbs (docs/sessions.md "Jobs", "Sub-agents"):
// `dunctl agent ls` (parent), `dunctl bash ls|kill|monitor` (any token, the
// caller's own jobs). The monitor settings (jobmonitor.go): every_secs,
// every_bytes, match, ignore, mute.

type lsParams struct {
	ID         string `json:"id"`
	Signal     string `json:"signal"`
	Every      string `json:"every"`
	EveryBytes string `json:"every_bytes"`
	Match      string `json:"match"`
	Ignore     string `json:"ignore"`
	Mute       string `json:"mute"`
	Heartbeat  string `json:"heartbeat"`
	Box        string `json:"box"`
}

// lsHandlers registers agent.ls and bash.*.
func (h *Harness) lsHandlers(srv *ctl.Server) {
	srv.Handle("agent.ls", func(ctx context.Context, c ctl.Caller, _ json.RawMessage) (any, error) {
		ph, err := parentOnly(c)
		if err != nil {
			return nil, err
		}
		return text(ph.agentLs(ctx)), nil
	})
	bash := func(f func(h *Harness, p lsParams) (string, error)) ctl.Handler {
		return func(_ context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, errors.New("no session for this token")
			}
			var p lsParams
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
			}
			out, err := f(ch, p)
			if err != nil {
				return nil, err
			}
			return text(out), nil
		}
	}
	srv.Handle("bash.ls", bash(func(h *Harness, _ lsParams) (string, error) { return h.jobsLs(), nil }))
	srv.Handle("bash.kill", bash(func(h *Harness, p lsParams) (string, error) {
		j, err := h.job(p.ID)
		if err != nil {
			return "", err
		}
		return h.kill(j, p.Signal)
	}))
	srv.Handle("bash.monitor", bash(func(h *Harness, p lsParams) (string, error) {
		j, err := h.job(p.ID)
		if err != nil {
			return "", err
		}
		return h.monitor(j, p)
	}))
}

// agentLs is one line per child: each step's child (its state is what
// its reports said; stepchild.go), then the other sessions dund lists as
// spawned by this one (a brief's, a discussion's, an artifact chat's).
// dunctl q <session>?depth=all is the whole tree below it.
func (h *Harness) agentLs(ctx context.Context) string {
	var lines []string
	r := h.root()
	onStep := map[string]bool{}
	for _, n := range r.currentPlan().Nodes {
		k := r.kidOn(n.ID)
		if k == nil {
			continue
		}
		onStep[k.id] = true
		r.control.mu.Lock()
		st := "running"
		if !k.running {
			st = "reported"
		}
		summary := "(no report yet)"
		if s := r.control.stats[n.ID]; s != nil && len(s.runs) > 0 && s.runs[len(s.runs)-1].Summary != "" && !k.running {
			summary = s.runs[len(s.runs)-1].Summary
		}
		r.control.mu.Unlock()
		lines = append(lines, fmt.Sprintf("step %s · child %s (%s) · %s · %s · %s · dunctl msg %s reaches it",
			n.ID, k.name, k.id, st, roundDur(time.Since(k.at)), oneLine(summary, 100), k.id))
	}
	// The rest of its children are dund's rows (SpawnedBy): a brief's, a
	// discussion's, an artifact chat's. A step's is listed above.
	rows, _ := h.peerRows(ctx)
	for _, c := range childRows(rows, h.SessionID()) {
		if onStep[c.ID] {
			continue
		}
		name := c.Name
		if name == "" {
			name = c.ID
		}
		lines = append(lines, fmt.Sprintf("child %s (%s) · %s · %s · dunctl msg %s reaches it", name, c.ID, c.State, oneLine(nameOr(c.Task, "(no task)"), 100), c.ID))
	}
	if len(lines) == 0 {
		return "No sub-agents. dunctl agent run --step N or --brief \"…\" starts one."
	}
	return strings.Join(lines, "\n")
}

// job is the caller's job N.
func (h *Harness) job(id string) (*bgJob, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(id), "#"))
	if err != nil {
		return nil, fmt.Errorf("a job number: %q", id)
	}
	j := h.bgJobByID(n)
	if j == nil {
		return nil, fmt.Errorf("no background job %d (dunctl bash ls lists yours)", n)
	}
	return j, nil
}

// noJobsLine is what jobsLs says when there is nothing to list.
const noJobsLine = "No background jobs: a bash command that outlives its wait becomes one."

// jobsLs is one line per background job of this harness.
func (h *Harness) jobsLs() string {
	list := h.bgJobList()
	if len(list) == 0 {
		return noJobsLine
	}
	lines := make([]string, len(list))
	for i, j := range list {
		lines[i] = j.line()
	}
	return strings.Join(lines, "\n")
}

// line is the job as `dunctl bash ls` writes it:
// 1 · pid 4321 · running · 12s · `make test` · out …/1.out · in …/1.in · monitor: end notice
func (j *bgJob) line() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	pid := "pid ?"
	if j.pgid > 0 {
		pid = fmt.Sprintf("pid %d", j.pgid)
	}
	state, run := "running", time.Since(j.started)
	if j.done {
		run = j.ended.Sub(j.started)
		switch r := j.res; {
		case r.Killed != "":
			state = "killed"
		case r.Err != "":
			state = "error (" + oneLine(r.Err, 60) + ")"
		default:
			state = fmt.Sprintf("exited %d", r.Code)
		}
	}
	parts := []string{strconv.Itoa(j.id), pid, state, roundDur(run).String(), "`" + oneLine(j.command, 60) + "`"}
	if j.logPath != "" {
		parts = append(parts, "out "+j.logPath)
	}
	if j.stdinPath != "" {
		parts = append(parts, "in "+j.stdinPath)
	}
	if b := j.boxPartLocked(time.Now()); b != "" {
		parts = append(parts, b) // its time against its box (box.go)
	}
	mon := monitorLine(j.mon)
	if j.hb != nil && !j.done && !j.mon.Mute {
		mon += ", heartbeat " + textfmt.ShortDur(j.hb.Interval())
	}
	return strings.Join(append(parts, "monitor: "+mon), " · ")
}

// monitorLine is a monitor in a few words.
func monitorLine(m bgMonitor) string {
	if m.Mute {
		return "muted"
	}
	var parts []string
	var every []string
	if m.EverySecs > 0 {
		every = append(every, fmt.Sprintf("%ds", m.EverySecs))
	}
	if m.EveryBytes > 0 {
		every = append(every, procstat.Bytes(float64(m.EveryBytes)))
	}
	if len(every) == 0 {
		parts = append(parts, "end notice")
	} else {
		parts = append(parts, "end notice, report every "+strings.Join(every, " or "))
	}
	if m.Match != nil {
		parts = append(parts, "match /"+m.Match.String()+"/")
	}
	if m.Ignore != nil {
		parts = append(parts, "ignore /"+m.Ignore.String()+"/")
	}
	return strings.Join(parts, ", ")
}

// signals are the signals `dunctl bash kill --signal` takes.
var signals = map[string]syscall.Signal{
	"TERM": syscall.SIGTERM, "INT": syscall.SIGINT, "HUP": syscall.SIGHUP, "KILL": syscall.SIGKILL,
	"QUIT": syscall.SIGQUIT, "USR1": syscall.SIGUSR1, "USR2": syscall.SIGUSR2,
	"STOP": syscall.SIGSTOP, "CONT": syscall.SIGCONT,
}

// kill ends job j (TERM: the jobs tool's kill, KILL after a grace) or
// sends its process group another signal. The job's end comes as its usual
// notice, in this call's result: the bash running dunctl bash kill is not
// handed off because the job ended (detachEndWait).
func (h *Harness) kill(j *bgJob, signal string) (string, error) {
	name := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(signal)), "SIG")
	if name == "" {
		name = "TERM"
	}
	sig, ok := signals[name]
	if !ok {
		return "", fmt.Errorf("signal %q: one of TERM, INT, HUP, KILL, QUIT, USR1, USR2, STOP, CONT", signal)
	}
	h.detachEndWait()
	if sig == syscall.SIGTERM {
		return j.killAndWait("model"), nil
	}
	j.mu.Lock()
	pgid, done := j.pgid, j.done
	if !done && sig == syscall.SIGKILL && j.killedBy == "" {
		j.killedBy, j.killAfter = "model", time.Since(j.started)
	}
	j.mu.Unlock()
	if done {
		return fmt.Sprintf("job %s already finished: %s", j.name(), j.status()), nil
	}
	if pgid <= 0 {
		return "", fmt.Errorf("job %s has no known process group (in a container): only TERM", j.name())
	}
	if err := syscall.Kill(-pgid, sig); err != nil {
		return "", fmt.Errorf("SIG%s to job %s: %v", name, j.name(), err)
	}
	select {
	case <-j.doneCh:
		return fmt.Sprintf("Sent SIG%s to job %s (process group %d); it ended: %s", name, j.name(), pgid, j.status()), nil
	case <-time.After(2 * time.Second):
		return fmt.Sprintf("Sent SIG%s to job %s (process group %d); it is still running.", name, j.name(), pgid), nil
	}
}

// detachEndWait keeps the exec running this call from being handed off
// when a job ends now: its wait no longer counts that end (workEnded). The
// end notice is queued all the same and rides the exec's result.
func (h *Harness) detachEndWait() {
	h.noteMu.Lock()
	h.endWaitCh = nil
	h.noteMu.Unlock()
}

// monitor applies the flags given (tuneJob, as the jobs tool does) and
// answers with the job's line.
func (h *Harness) monitor(j *bgJob, p lsParams) (string, error) {
	var everySecs, everyBytes *int
	var mute *bool
	if p.Every != "" {
		n, err := parseEvery(p.Every)
		if err != nil {
			return "", err
		}
		everySecs = &n
	}
	if p.EveryBytes != "" {
		n, err := strconv.Atoi(strings.TrimSpace(p.EveryBytes))
		if err != nil || n < 0 {
			return "", fmt.Errorf("--every-bytes %q: a number of bytes, 0 off", p.EveryBytes)
		}
		everyBytes = &n
	}
	if p.Mute != "" {
		var m bool
		switch strings.ToLower(strings.TrimSpace(p.Mute)) {
		case "on", "true", "yes", "1":
			m = true
		case "off", "false", "no", "0":
		default:
			return "", fmt.Errorf("--mute %q: on or off", p.Mute)
		}
		mute = &m
	}
	told := tuneJob(h, j, everyBytes, everySecs, p.Match, p.Ignore, mute, "")
	if told != "" {
		told = strings.Replace(told, "every_secs", "--every", 1) + "\n"
	}
	if p.Heartbeat != "" {
		hb, err := j.setHeartbeat(p.Heartbeat)
		if err != nil {
			return "", err
		}
		told += hb + "\n"
	}
	if p.Box != "" {
		d, err := planfile.ParseBox(p.Box)
		if err != nil {
			return "", fmt.Errorf("--box: %w", err)
		}
		j.armBox(d) // a new box from now (box.go)
		told += fmt.Sprintf("A new box: %s from now.\n", fmtDeadline(d))
	}
	return told + j.line(), nil
}

// parseEvery is --every: 30s, 2m, 90 (seconds), 0 or off.
func parseEvery(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "off" {
		return 0, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("--every %q: a duration (60s, 2m), 0 off", s)
	}
	return int(d.Round(time.Second) / time.Second), nil
}
